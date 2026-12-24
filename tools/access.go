package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Who may use the server and what each may do: API tokens, and the roles the acl grants users and tokens on a path. A token may do no more than its
// user, so a role a token needs is granted to both.

// token is one API token.
type token struct {
	Token   string `json:"token"             jsonschema:"the token's ID, user@realm!name: what signs in with its secret, and what acl_grant takes"`
	User    string `json:"user"              jsonschema:"the user it belongs to, which it may never do more than"`
	Name    string `json:"name"              jsonschema:"its name, unique to its user"`
	Enabled bool   `json:"enabled"           jsonschema:"whether it signs in: one disabled is refused"`
	Expires string `json:"expires,omitempty" jsonschema:"when it stops signing in, in RFC 3339; absent when it never does"`
	Comment string `json:"comment,omitempty" jsonschema:"what it is for, as whoever made it wrote"`
}

// grant is one entry of the acl: a role given to a user, token or group on a path.
type grant struct {
	Path      string `json:"path"      jsonschema:"where the role applies: /, /datastore/backups, /datastore/backups/lab, /remote/offsite, /system and so on"`
	Role      string `json:"role"      jsonschema:"the role, whose privileges role_list gives"`
	Who       string `json:"who"       jsonschema:"the user, token (user@realm!name) or group it is granted to"`
	WhoType   string `json:"who_type"  jsonschema:"user, which a token is too, or group"`
	Propagate bool   `json:"propagate" jsonschema:"whether it applies below the path too: to a datastore's namespaces, say"`
}

// secretOut is a secret a write made: in a file of its own when one was named, and otherwise once in the answer.
type secretOut struct {
	Secret     string `json:"secret,omitempty"      jsonschema:"the token's secret, shown this once and never again: absent when secret_file was given, and on a dry run"`
	SecretFile string `json:"secret_file,omitempty" jsonschema:"the file the secret was written to, readable by its owner alone"`
}

// secretFileSchema is the secret_file argument, in words.
var secretFileSchema = map[string]any{"type": "string", "description": "a file to write the secret to, readable by its owner alone, on the machine this MCP server runs on: an absolute path to a file that is not there yet. Without it the secret is in the answer, once, and is kept in the chat"}

// keepSecret puts a secret where it was asked to go: in a new file only its owner may read, or in the answer.
func keepSecret(secret, file string) (secretOut, error) {
	if file == "" {
		return secretOut{Secret: secret}, nil
	}

	f, err := os.OpenFile(filepath.Clean(file), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return secretOut{}, fmt.Errorf("the secret could not be written to %s: %w", file, err)
	}
	if _, err := f.WriteString(secret + "\n"); err != nil {
		_ = f.Close()

		return secretOut{}, fmt.Errorf("the secret could not be written to %s: %w", file, err)
	}
	if err := f.Close(); err != nil {
		return secretOut{}, fmt.Errorf("the secret could not be written to %s: %w", file, err)
	}

	return secretOut{SecretFile: file}, nil
}

// checkSecretFile refuses a file the secret cannot go to, before anything is made: it must be absolute, not there yet, in a folder that is.
func checkSecretFile(file string) error {
	if file == "" {
		return nil
	}
	if !filepath.IsAbs(file) {
		return fmt.Errorf("secret_file must be an absolute path, not %q", file)
	}
	if _, err := os.Stat(file); err == nil {
		return fmt.Errorf("secret_file %s is there already: a secret is never written over a file", file)
	}
	if info, err := os.Stat(filepath.Dir(file)); err != nil || !info.IsDir() {
		return fmt.Errorf("secret_file %s is in no folder there is", file)
	}

	return nil
}

// tokenID splits user@realm!name, or joins a user and a name into one.
func tokenID(user, name string) (owner, tokenName string, err error) {
	if u, n, ok := strings.Cut(name, "!"); ok {
		if user != "" && user != u {
			return "", "", fmt.Errorf("the token %s is not %s's", name, user)
		}
		user, name = u, n
	}
	if !strings.Contains(user, "@") || name == "" {
		return "", "", errors.New("user and name are required: a user as user@realm, and the token's name, or the token whole as user@realm!name")
	}

	return user, name, nil
}

// tokens are every token of the users named, or of every user.
func (r *registry) tokens(ctx context.Context, user string) ([]token, error) {
	users := []string{user}
	if user == "" {
		res, err := r.pbs.GetAccessUsers(ctx)
		if err != nil {
			return nil, fmt.Errorf("listing the users: %w", err)
		}
		users = users[:0]
		for _, u := range res.Answer {
			users = append(users, u.Userid)
		}
	}

	out := []token{}
	for _, u := range users {
		res, err := r.pbs.GetAccessUsersByUseridToken(ctx, u)
		if err != nil {
			return nil, fmt.Errorf("listing the tokens of %s: %w", u, err)
		}
		for _, t := range res.Answer {
			_, name, _ := strings.Cut(t.Tokenid, "!")
			out = append(out, token{Token: t.Tokenid, User: u, Name: cmp.Or(t.TokenName, name), Enabled: onUnlessSet(t.Enable), Expires: expires(t.Expire), Comment: t.Comment})
		}
	}
	slices.SortFunc(out, func(a, b token) int { return cmp.Compare(a.Token, b.Token) })

	return out, nil
}

// onUnlessSet reads a switch the server leaves out when it is on.
func onUnlessSet(v *bool) bool {
	return v == nil || *v
}

// expires is when an account or token stops signing in, or nothing when it never does.
func expires(at int) string {
	if at == 0 {
		return ""
	}

	return unix(at)
}

// grants are the acl's entries, all of them or those on one path.
func (r *registry) grants(ctx context.Context, at string) ([]grant, error) {
	opts := pbs.GetAccessAclOptions{}
	if at != "" {
		opts = pbs.GetAccessAclOptions{Path: at, Exact: new(true)}
	}
	res, err := r.pbs.GetAccessAcl(ctx, opts)
	if err != nil {
		return nil, fmt.Errorf("reading the acl: %w", err)
	}

	out := make([]grant, 0, len(res.Answer))
	for _, a := range res.Answer {
		out = append(out, grant{Path: a.Path, Role: a.Roleid, Who: a.Ugid, WhoType: a.UgidType, Propagate: a.Propagate})
	}
	slices.SortFunc(out, func(a, b grant) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Who, b.Who), cmp.Compare(a.Role, b.Role))
	})

	return out, nil
}

// storePath is where a role on a datastore, or a namespace in it, is granted.
func storePath(store, ns string) string {
	if ns == "" {
		return "/datastore/" + store
	}

	return "/datastore/" + store + "/" + strings.Trim(ns, "/")
}

func registerAccessTools(r *registry) {
	type tokenListIn struct {
		User string `json:"user,omitempty" jsonschema:"one user's tokens alone, as user@realm; every user's without it"`
		mcpregistry.PageIn
	}
	type tokenListOut struct {
		Tokens []token `json:"tokens" jsonschema:"the tokens, by ID"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "token_list",
		Description: "List the API tokens, every user's or one's: each with whether it signs in, when it stops, and what it is for. A token's secret is never shown again once made. acl_list says what each may do.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in tokenListIn) (*mcp.CallToolResult, tokenListOut, error) {
		all, err := r.tokens(ctx, in.User)
		if err != nil {
			return nil, tokenListOut{}, err
		}
		out := tokenListOut{}
		out.Tokens, out.PageOut = mcpregistry.Page(all, in.PageIn)

		return nil, out, nil
	})

	tokenSettings := map[string]any{
		"comment": map[string]any{"type": "string", "description": "what the token is for"},
		"enabled": map[string]any{"type": "boolean", "description": "whether it signs in; true unless given"},
		"expires": map[string]any{"type": "string", "description": "when it stops signing in, in RFC 3339 or as seconds since 1970; never unless given, and 0 never"},
	}
	type tokenCreateIn struct {
		User       string `json:"user"`
		Name       string `json:"name"`
		Comment    string `json:"comment,omitempty"`
		Enabled    *bool  `json:"enabled,omitempty"`
		Expires    string `json:"expires,omitempty"`
		SecretFile string `json:"secret_file,omitempty"`
		DryRun     bool   `json:"dry_run,omitempty"`
	}
	type tokenOut struct {
		changed
		Token string `json:"token" jsonschema:"the token's ID, user@realm!name"`
		secretOut
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "token_create",
		Description: "Make an API token for a user. It may do only what the acl grants both it and its user: acl_grant gives it a role, or backup_token_create makes one that backs up into one datastore in a single call. Its secret is shown once and never again: secret_file writes it to a file instead of the answer. dry_run says what would be made.",
		InputSchema: objectSchema(withProps(tokenSettings, map[string]any{
			"user":        map[string]any{"type": "string", "description": "the user it is for, as user@realm"},
			"name":        map[string]any{"type": "string", "description": "the token's name, unique to its user: letters, digits, '.', '-' and '_'; or the token whole as user@realm!name"},
			"secret_file": secretFileSchema,
			"dry_run":     map[string]any{"type": "boolean", "description": "say what would be made, and make nothing"},
		}), "name"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in tokenCreateIn) (*mcp.CallToolResult, tokenOut, error) {
		user, name, err := tokenID(in.User, in.Name)
		if err != nil {
			return nil, tokenOut{}, err
		}
		expire, err := expiry(in.Expires)
		if err != nil {
			return nil, tokenOut{}, err
		}
		if err := checkSecretFile(in.SecretFile); err != nil {
			return nil, tokenOut{}, err
		}
		have, err := r.tokens(ctx, user)
		if err != nil {
			return nil, tokenOut{}, err
		}
		id := user + "!" + name
		if slices.ContainsFunc(have, func(t token) bool { return t.Token == id }) {
			return nil, tokenOut{}, fmt.Errorf("there is a token %s already: token_update with regenerate gives it a new secret", id)
		}

		out := tokenOut{Changes: []string{}, DryRun: in.DryRun, Token: id}
		out.did("would make the token %s", "made the token %s", id)
		if in.DryRun {
			return nil, out, nil
		}

		res, err := r.pbs.PostAccessUsersByUseridTokenByTokenName(ctx, user, name, pbs.PostAccessUsersByUseridTokenByTokenNameRequest{Comment: in.Comment, Enable: in.Enabled, Expire: expire})
		if err != nil {
			return nil, tokenOut{}, fmt.Errorf("the token %s was not made: %w", id, err)
		}
		if res.Answer == nil || res.Answer.Value == "" {
			return nil, tokenOut{}, fmt.Errorf("the token %s was made, and the server gave no secret for it: token_update with regenerate gives it one", id)
		}
		if out.secretOut, err = keepSecret(res.Answer.Value, in.SecretFile); err != nil {
			return nil, tokenOut{}, fmt.Errorf("the token %s was made, and %w: token_update with regenerate gives it a new one", id, err)
		}
		out.noted("it may do nothing until acl_grant gives it and its user a role")

		return nil, out, nil
	})

	type tokenUpdateIn struct {
		User       string `json:"user"`
		Name       string `json:"name"`
		Comment    string `json:"comment,omitempty"`
		Enabled    *bool  `json:"enabled,omitempty"`
		Expires    string `json:"expires,omitempty"`
		Regenerate bool   `json:"regenerate,omitempty"`
		SecretFile string `json:"secret_file,omitempty"`
		DryRun     bool   `json:"dry_run,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "token_update",
		Description: "Change an API token: its comment, whether it signs in, when it stops, or, with regenerate, its secret, which the old one then no longer signs in with. A new secret is shown once: secret_file writes it to a file instead. dry_run says what would change.",
		InputSchema: objectSchema(withProps(tokenSettings, map[string]any{
			"user":        map[string]any{"type": "string", "description": "the user it belongs to, as user@realm"},
			"name":        map[string]any{"type": "string", "description": "the token's name, or the token whole as user@realm!name"},
			"regenerate":  map[string]any{"type": "boolean", "description": "give it a new secret: whatever signs in with the old one is refused from then on"},
			"secret_file": secretFileSchema,
			"dry_run":     map[string]any{"type": "boolean", "description": "say what would change, and change nothing"},
		}), "name"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in tokenUpdateIn) (*mcp.CallToolResult, tokenOut, error) {
		user, name, err := tokenID(in.User, in.Name)
		if err != nil {
			return nil, tokenOut{}, err
		}
		expire, err := expiry(in.Expires)
		if err != nil {
			return nil, tokenOut{}, err
		}
		if in.SecretFile != "" && !in.Regenerate {
			return nil, tokenOut{}, errors.New("secret_file is for a new secret: regenerate makes one")
		}
		if err := checkSecretFile(in.SecretFile); err != nil {
			return nil, tokenOut{}, err
		}
		have, err := r.tokens(ctx, user)
		if err != nil {
			return nil, tokenOut{}, err
		}
		id := user + "!" + name
		was, err := found(have, id, "token", func(t token) string { return t.Token })
		if err != nil {
			return nil, tokenOut{}, err
		}

		out := tokenOut{Changes: []string{}, DryRun: in.DryRun, Token: id}
		if in.Comment != "" && in.Comment != was.Comment {
			out.did("would change its comment from %q to %q", "changed its comment from %q to %q", was.Comment, in.Comment)
		}
		if in.Enabled != nil && *in.Enabled != was.Enabled {
			out.did("would %s it", "%sd it", map[bool]string{true: "enable", false: "disable"}[*in.Enabled])
		}
		if in.Expires != "" && expires(expire) != was.Expires {
			out.did("would have it expire %s", "had it expire %s", orNothing(expires(expire), "never"))
		}
		if in.Regenerate {
			out.did("would give it a new secret: the old one would no longer sign in", "gave it a new secret: the old one no longer signs in")
		}
		if len(out.Changes) == 0 {
			out.noted("the token %s is as asked already", id)

			return nil, out, nil
		}
		if in.DryRun {
			return nil, out, nil
		}

		req := pbs.PutAccessUsersByUseridTokenByTokenNameRequest{Comment: in.Comment, Enable: in.Enabled, Expire: expire}
		if in.Regenerate {
			req.Regenerate = new(true)
		}
		if in.Expires != "" && expire == 0 {
			req.Delete = []string{"expire"}
		}
		res, err := r.pbs.PutAccessUsersByUseridTokenByTokenName(ctx, user, name, req)
		if err != nil {
			return nil, tokenOut{}, fmt.Errorf("the token %s was not changed: %w", id, err)
		}
		if in.Regenerate {
			if res.Answer == nil || res.Answer.Secret == "" {
				return nil, tokenOut{}, fmt.Errorf("the token %s was given a new secret, and the server did not say it: regenerate again", id)
			}
			if out.secretOut, err = keepSecret(res.Answer.Secret, in.SecretFile); err != nil {
				return nil, tokenOut{}, fmt.Errorf("the token %s was given a new secret, and %w: regenerate again", id, err)
			}
		}

		return nil, out, nil
	})

	type tokenDeleteIn struct {
		User    string `json:"user,omitempty"    jsonschema:"the user it belongs to, as user@realm"`
		Name    string `json:"name"              jsonschema:"the token's name, or the token whole as user@realm!name"`
		Confirm bool   `json:"confirm,omitempty" jsonschema:"remove it: without this nothing is removed, and the answer says what would go"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "token_delete",
		Description: "Remove an API token, and with it every role the acl grants it: whatever signs in with it is refused from then on. Without confirm it says what would go and removes nothing.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in tokenDeleteIn) (*mcp.CallToolResult, removal, error) {
		user, name, err := tokenID(in.User, in.Name)
		if err != nil {
			return nil, removal{}, err
		}
		have, err := r.tokens(ctx, user)
		if err != nil {
			return nil, removal{}, err
		}
		id := user + "!" + name
		if _, err := found(have, id, "token", func(t token) string { return t.Token }); err != nil {
			return nil, removal{}, err
		}
		grants, err := r.grants(ctx, "")
		if err != nil {
			return nil, removal{}, err
		}

		out := removal{}
		out.goes("the token %s: whatever signs in with it is refused", id)
		for _, g := range grants {
			if g.Who == id {
				out.goes("its role %s on %s", g.Role, g.Path)
			}
		}
		if !in.Confirm {
			out.Note = "nothing was removed: call again with confirm to remove it"

			return nil, out, nil
		}
		if _, err := r.pbs.DeleteAccessUsersByUseridTokenByTokenName(ctx, user, name); err != nil {
			return nil, removal{}, fmt.Errorf("the token %s was not removed: %w", id, err)
		}
		out.done()

		return nil, out, nil
	})

	type backupTokenIn struct {
		Datastore  string `json:"datastore"`
		Namespace  string `json:"namespace,omitempty"`
		User       string `json:"user"`
		Name       string `json:"name,omitempty"`
		Role       string `json:"role,omitempty"`
		Comment    string `json:"comment,omitempty"`
		SecretFile string `json:"secret_file,omitempty"`
		DryRun     bool   `json:"dry_run,omitempty"`
	}
	type backupTokenOut struct {
		changed
		Token string `json:"token" jsonschema:"the token's ID, user@realm!name: what a Proxmox VE storage takes as its username"`
		secretOut
		Server      string `json:"server"                jsonschema:"the server's address, as this MCP server reaches it"`
		Port        string `json:"port"                  jsonschema:"the port it answers on"`
		Datastore   string `json:"datastore"             jsonschema:"the datastore the token backs up into"`
		Namespace   string `json:"namespace,omitempty"   jsonschema:"the namespace in it, when it backs up into one"`
		Fingerprint string `json:"fingerprint,omitempty" jsonschema:"the SHA-256 fingerprint of the server's certificate, which a Proxmox VE storage takes to trust it; absent when this MCP server's token may not see it"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "backup_token_create",
		Description: "Make what a backup client, such as a Proxmox VE storage, signs in with to back up into one datastore or a namespace in it: the user when it is not there, its API token, and a role on that place for both. The namespace is made when it is not there. Answers the token, its secret, and the server's address and fingerprint, which is all a Proxmox VE storage takes. The secret is shown once: secret_file writes it to a file instead. dry_run says what would be made.",
		InputSchema: objectSchema(map[string]any{
			"datastore":   map[string]any{"type": "string", "description": "the datastore it backs up into, as datastore_list gives it"},
			"namespace":   map[string]any{"type": "string", "description": "a namespace in it to back up into alone, made when it is not there; the datastore's top level without it"},
			"user":        map[string]any{"type": "string", "description": "the user the token is for, as user@realm: made when it is not there, in the pbs realm, with no password, so it signs in only by its tokens"},
			"name":        map[string]any{"type": "string", "description": "the token's name, unique to its user; backup unless given"},
			"role":        map[string]any{"type": "string", "description": "the role on the datastore or namespace: DatastoreBackup unless given, which backs up and restores its own backups; DatastorePowerUser also lets it prune them, as a Proxmox VE storage's retention does"},
			"comment":     map[string]any{"type": "string", "description": "what the token is for, such as the cluster it backs up"},
			"secret_file": secretFileSchema,
			"dry_run":     map[string]any{"type": "boolean", "description": "say what would be made, and make nothing"},
		}, "datastore", "user"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in backupTokenIn) (*mcp.CallToolResult, backupTokenOut, error) {
		user, name, err := tokenID(in.User, cmp.Or(in.Name, "backup"))
		if err != nil {
			return nil, backupTokenOut{}, err
		}
		if err := checkSecretFile(in.SecretFile); err != nil {
			return nil, backupTokenOut{}, err
		}
		role := cmp.Or(in.Role, "DatastoreBackup")
		ns := strings.Trim(in.Namespace, "/")
		host, port := r.serverHost()
		id := user + "!" + name
		out := backupTokenOut{Changes: []string{}, DryRun: in.DryRun, Token: id, Server: host, Port: port, Datastore: in.Datastore, Namespace: ns}

		stores, err := r.pbs.GetConfigDatastore(ctx)
		if err != nil {
			return nil, backupTokenOut{}, err
		}
		if _, err := found(stores.Answer, in.Datastore, "datastore", func(d pbs.GetConfigDatastoreAnswer) string { return d.Name }); err != nil {
			return nil, backupTokenOut{}, err
		}
		makeNS := false
		if ns != "" {
			var have []string
			if have, err = r.namespaceNames(ctx, in.Datastore); err != nil {
				return nil, backupTokenOut{}, err
			}
			if !slices.Contains(have, ns) {
				parent, _ := path.Split(ns)
				if parent = strings.TrimSuffix(parent, "/"); parent != "" && !slices.Contains(have, parent) {
					return nil, backupTokenOut{}, fmt.Errorf("%s has no namespace %s to make %s in: namespace_create makes it first", in.Datastore, parent, ns)
				}
				makeNS = true
				out.did("would make the namespace %s in %s", "made the namespace %s in %s", ns, in.Datastore)
			}
		}
		users, err := r.pbs.GetAccessUsers(ctx)
		if err != nil {
			return nil, backupTokenOut{}, fmt.Errorf("listing the users: %w", err)
		}
		makeUser := !slices.ContainsFunc(users.Answer, func(u pbs.GetAccessUsersAnswer) bool { return u.Userid == user })
		if makeUser {
			if !strings.HasSuffix(user, "@pbs") {
				return nil, backupTokenOut{}, fmt.Errorf("there is no user %s, and only a user of the pbs realm is made here: name one such as %s@pbs", user, strings.Split(user, "@")[0])
			}
			out.did("would make the user %s, which signs in only by its tokens", "made the user %s, which signs in only by its tokens", user)
		} else {
			var tokens []token
			if tokens, err = r.tokens(ctx, user); err != nil {
				return nil, backupTokenOut{}, err
			}
			if slices.ContainsFunc(tokens, func(t token) bool { return t.Token == id }) {
				return nil, backupTokenOut{}, fmt.Errorf("there is a token %s already: name another, or token_update with regenerate gives it a new secret", id)
			}
		}
		place := storePath(in.Datastore, ns)
		out.did("would grant %s the role %s on %s", "granted %s the role %s on %s", user, role, place)
		out.did("would make the token %s", "made the token %s", id)
		out.did("would grant %s the role %s on %s", "granted %s the role %s on %s", id, role, place)
		out.Fingerprint = r.fingerprint(ctx)
		if in.DryRun {
			return nil, out, nil
		}

		if makeUser {
			if _, err := r.pbs.PostAccessUsers(ctx, pbs.PostAccessUsersRequest{Userid: user, Comment: in.Comment}); err != nil {
				return nil, backupTokenOut{}, fmt.Errorf("the user %s was not made: %w", user, err)
			}
		}
		if makeNS {
			parent, base := path.Split(ns)
			if _, err := r.pbs.PostAdminDatastoreByStoreNamespace(ctx, in.Datastore, pbs.PostAdminDatastoreByStoreNamespaceRequest{Name: base, Parent: strings.TrimSuffix(parent, "/")}); err != nil {
				return nil, backupTokenOut{}, fmt.Errorf("the namespace %s was not made: %w", ns, err)
			}
		}
		if _, err := r.pbs.PutAccessAcl(ctx, pbs.PutAccessAclRequest{Path: place, Role: role, AuthId: user}); err != nil {
			return nil, backupTokenOut{}, fmt.Errorf("%s was not granted %s on %s: %w", user, role, place, err)
		}
		res, err := r.pbs.PostAccessUsersByUseridTokenByTokenName(ctx, user, name, pbs.PostAccessUsersByUseridTokenByTokenNameRequest{Comment: in.Comment})
		if err != nil {
			return nil, backupTokenOut{}, fmt.Errorf("the token %s was not made: %w", id, err)
		}
		if res.Answer == nil || res.Answer.Value == "" {
			return nil, backupTokenOut{}, fmt.Errorf("the token %s was made, and the server gave no secret for it: token_update with regenerate gives it one", id)
		}
		if out.secretOut, err = keepSecret(res.Answer.Value, in.SecretFile); err != nil {
			return nil, backupTokenOut{}, fmt.Errorf("the token %s was made, and %w: token_update with regenerate gives it a new one", id, err)
		}
		if _, err := r.pbs.PutAccessAcl(ctx, pbs.PutAccessAclRequest{Path: place, Role: role, AuthId: id}); err != nil {
			return nil, backupTokenOut{}, fmt.Errorf("the token %s was made, and was not granted %s on %s: %w; acl_grant grants it", id, role, place, err)
		}

		return nil, out, nil
	})

	type aclListIn struct {
		Path string `json:"path,omitempty" jsonschema:"one path's entries alone, such as /datastore/backups; every entry without it"`
		Who  string `json:"who,omitempty"  jsonschema:"one user's, token's or group's entries alone"`
		mcpregistry.PageIn
	}
	type aclListOut struct {
		Grants []grant `json:"grants" jsonschema:"the roles granted, by path"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "acl_list",
		Description: "List who may do what where: each role granted to a user, token or group on a path, and whether it applies below the path too. A token may do no more than its user, so what a token may do is what both are granted. role_list says what each role allows.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in aclListIn) (*mcp.CallToolResult, aclListOut, error) {
		all, err := r.grants(ctx, in.Path)
		if err != nil {
			return nil, aclListOut{}, err
		}
		if in.Who != "" {
			all = slices.DeleteFunc(all, func(g grant) bool { return g.Who != in.Who })
		}
		out := aclListOut{}
		out.Grants, out.PageOut = mcpregistry.Page(all, in.PageIn)

		return nil, out, nil
	})

	type aclIn struct {
		Who       string `json:"who"                 jsonschema:"the user (user@realm), token (user@realm!name) or group it is granted to"`
		Role      string `json:"role"                jsonschema:"the role, as role_list gives it: DatastoreBackup, DatastoreReader, Audit, Admin and so on"`
		Path      string `json:"path"                jsonschema:"where the role applies: /, /datastore/backups, /datastore/backups/lab, /remote/offsite, /system and so on"`
		Group     bool   `json:"group,omitempty"     jsonschema:"who is a group, not a user or token"`
		Propagate *bool  `json:"propagate,omitempty" jsonschema:"whether it applies below the path too, to a datastore's namespaces say; true unless given"`
		DryRun    bool   `json:"dry_run,omitempty"   jsonschema:"say what would change, and change nothing"`
	}
	acl := func(ctx context.Context, in aclIn, revoke bool) (changed, error) {
		if in.Path == "" || in.Role == "" || in.Who == "" {
			return changed{}, errors.New("path, role and who are required")
		}
		have, err := r.grants(ctx, in.Path)
		if err != nil {
			return changed{}, err
		}
		there := slices.ContainsFunc(have, func(g grant) bool { return g.Who == in.Who && g.Role == in.Role })

		out := changed{Changes: []string{}, DryRun: in.DryRun}
		switch {
		case revoke && !there:
			out.noted("%s has no role %s on %s, so there is nothing to take away", in.Who, in.Role, in.Path)

			return out, nil
		case revoke:
			out.did("would take the role %s on %s away from %s", "took the role %s on %s away from %s", in.Role, in.Path, in.Who)
		case there && in.Propagate == nil:
			out.noted("%s has the role %s on %s already", in.Who, in.Role, in.Path)

			return out, nil
		default:
			out.did("would grant %s the role %s on %s", "granted %s the role %s on %s", in.Who, in.Role, in.Path)
		}
		if in.DryRun {
			return out, nil
		}

		req := pbs.PutAccessAclRequest{Path: in.Path, Role: in.Role, Propagate: in.Propagate}
		if in.Group {
			req.Group = in.Who
		} else {
			req.AuthId = in.Who
		}
		if revoke {
			req.Delete = new(true)
		}
		if _, err := r.pbs.PutAccessAcl(ctx, req); err != nil {
			return changed{}, fmt.Errorf("the acl was not changed: %w", err)
		}
		if !revoke && strings.Contains(in.Who, "!") {
			out.noted("a token may do no more than its user, so its user needs a role that allows as much")
		}

		return out, nil
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "acl_grant",
		Description: "Grant a user, token or group a role on a path, such as DatastoreBackup on /datastore/backups/pve for a Proxmox VE's token. A token may do no more than its user, so grant its user the role too. dry_run says what would change.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in aclIn) (*mcp.CallToolResult, changed, error) {
		out, err := acl(ctx, in, false)

		return nil, out, err
	})
	add(r, writeTool, &mcp.Tool{
		Name:        "acl_revoke",
		Description: "Take a role on a path away from a user, token or group. What else it is granted, here or on a path above, it keeps: acl_list shows what is left. dry_run says what would change.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in aclIn) (*mcp.CallToolResult, changed, error) {
		out, err := acl(ctx, in, true)

		return nil, out, err
	})

	type role struct {
		Role       string   `json:"role"              jsonschema:"its name, as acl_grant takes it"`
		Privileges []string `json:"privileges"        jsonschema:"what it allows: Datastore.Backup, Sys.Audit and so on"`
		Comment    string   `json:"comment,omitempty" jsonschema:"what it is for, in the server's words"`
	}
	type roleListOut struct {
		Roles []role `json:"roles" jsonschema:"every role, by name"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "role_list",
		Description: "List the roles acl_grant grants, each with the privileges it allows. The roles are the server's own, and fixed.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpregistry.PageIn) (*mcp.CallToolResult, roleListOut, error) {
		res, err := r.pbs.GetAccessRoles(ctx)
		if err != nil {
			return nil, roleListOut{}, fmt.Errorf("listing the roles: %w", err)
		}
		all := make([]role, 0, len(res.Answer))
		for _, rl := range res.Answer {
			privs := slices.Clone(rl.Privs)
			slices.Sort(privs)
			all = append(all, role{Role: rl.Roleid, Privileges: privs, Comment: rl.Comment})
		}
		slices.SortFunc(all, func(a, b role) int { return cmp.Compare(a.Role, b.Role) })
		out := roleListOut{}
		out.Roles, out.PageOut = mcpregistry.Page(all, in)

		return nil, out, nil
	})

	type permissionsIn struct {
		Who  string `json:"who,omitempty"  jsonschema:"the user or token to ask about, as user@realm or user@realm!name; this MCP server's own token without it"`
		Path string `json:"path,omitempty" jsonschema:"one path alone, such as /datastore/backups/lab; every path with a role on it without it"`
		mcpregistry.PageIn
	}
	type permission struct {
		Path       string   `json:"path"       jsonschema:"the path"`
		Privileges []string `json:"privileges" jsonschema:"what may be done there, for a token what both it and its user are granted"`
	}
	type permissionsOut struct {
		Who         string       `json:"who,omitempty" jsonschema:"who was asked about; absent for this MCP server's own token"`
		Permissions []permission `json:"permissions"   jsonschema:"what they may do, by path"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "permission_list",
		Description: "Say what a user or token may do, path by path, as the server works it out from the acl: for a token, only what both it and its user are granted. Asking about another needs Sys.Audit on /access.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in permissionsIn) (*mcp.CallToolResult, permissionsOut, error) {
		res, err := r.pbs.GetAccessPermissions(ctx, pbs.GetAccessPermissionsOptions{AuthId: in.Who, Path: in.Path})
		if err != nil {
			return nil, permissionsOut{}, fmt.Errorf("asking what %s may do: %w", orNothing(in.Who, "the token"), err)
		}
		all := []permission{}
		for _, p := range slices.Sorted(maps.Keys(res.Answer)) {
			var privs []string
			for name, allowed := range res.Answer[p] {
				if allowed {
					privs = append(privs, name)
				}
			}
			slices.Sort(privs)
			all = append(all, permission{Path: p, Privileges: privs})
		}
		out := permissionsOut{Who: in.Who}
		out.Permissions, out.PageOut = mcpregistry.Page(all, in.PageIn)

		return nil, out, nil
	})

	type factor struct {
		ID          string `json:"id"`
		Type        string `json:"type"                  jsonschema:"totp, an app's codes; webauthn, a security key; recovery, one-off codes; yubico, a YubiKey's codes"`
		Description string `json:"description,omitempty"`
		Created     string `json:"created"               jsonschema:"when it was added, in RFC 3339"`
		Enabled     bool   `json:"enabled"`
	}
	type userFactors struct {
		User        string   `json:"user"`
		Factors     []factor `json:"factors"                jsonschema:"the second factors it signs in with"`
		CodesLocked bool     `json:"codes_locked,omitempty" jsonschema:"whether too many wrong app codes have locked them out of signing in with one, until user_unlock"`
		LockedUntil string   `json:"locked_until,omitempty" jsonschema:"until when too many wrong second factors keep it from signing in at all, in RFC 3339"`
	}
	type tfaListIn struct {
		User string `json:"user,omitempty" jsonschema:"one user alone, as user@realm"`
		mcpregistry.PageIn
	}
	type tfaListOut struct {
		Users []userFactors `json:"users" jsonschema:"each user with a second factor, by name"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "tfa_list",
		Description: "List who signs in with a second factor, such as an app's codes, a security key or one-off recovery codes, and who is locked out by too many wrong ones. Adding or removing one needs that user's own password, so it is done in the web interface, not through a token.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in tfaListIn) (*mcp.CallToolResult, tfaListOut, error) {
		res, err := r.pbs.GetAccessTfa(ctx)
		if err != nil {
			return nil, tfaListOut{}, fmt.Errorf("listing the second factors: %w", err)
		}
		all := []userFactors{}
		for _, u := range res.Answer {
			if in.User != "" && u.Userid != in.User {
				continue
			}
			uf := userFactors{User: u.Userid, Factors: []factor{}, CodesLocked: u.TotpLocked}
			if u.TfaLockedUntil > 0 {
				uf.LockedUntil = unix(u.TfaLockedUntil)
			}
			for _, e := range u.Entries {
				uf.Factors = append(uf.Factors, factor{ID: e.Id, Type: e.Type, Description: e.Description, Created: unix(e.Created), Enabled: onUnlessSet(e.Enable)})
			}
			all = append(all, uf)
		}
		slices.SortFunc(all, func(a, b userFactors) int { return cmp.Compare(a.User, b.User) })
		out := tfaListOut{}
		out.Users, out.PageOut = mcpregistry.Page(all, in.PageIn)

		return nil, out, nil
	})

	type unlockIn struct {
		User   string `json:"user"              jsonschema:"the user, as user@realm"`
		DryRun bool   `json:"dry_run,omitempty" jsonschema:"say what would change, and change nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "user_unlock",
		Description: "Let a user sign in with their second factor again after too many wrong codes locked them out. tfa_list says who is locked. dry_run says what would change.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in unlockIn) (*mcp.CallToolResult, changed, error) {
		if in.User == "" {
			return nil, changed{}, errors.New("user is required: the user, as user@realm")
		}
		res, err := r.pbs.GetAccessTfa(ctx)
		if err != nil {
			return nil, changed{}, fmt.Errorf("listing the second factors: %w", err)
		}
		i := slices.IndexFunc(res.Answer, func(u pbs.GetAccessTfaAnswer) bool { return u.Userid == in.User })
		if i < 0 {
			return nil, changed{}, fmt.Errorf("%s has no second factor to be locked out of: tfa_list gives those who have", in.User)
		}

		out := changed{Changes: []string{}, DryRun: in.DryRun}
		if u := res.Answer[i]; !u.TotpLocked && u.TfaLockedUntil <= int(time.Now().Unix()) {
			out.noted("%s is not locked out", in.User)

			return nil, out, nil
		}
		out.did("would let %s sign in with a second factor again", "let %s sign in with a second factor again", in.User)
		if in.DryRun {
			return nil, out, nil
		}
		if _, err := r.pbs.PutAccessUsersByUseridUnlockTfa(ctx, in.User); err != nil {
			return nil, changed{}, fmt.Errorf("%s was not unlocked: %w", in.User, err)
		}

		return nil, out, nil
	})
}

// expiry reads when something stops signing in: RFC 3339, seconds since 1970, or 0 for never. Nothing given is 0 too.
func expiry(value string) (int, error) {
	if value == "" || value == "0" {
		return 0, nil
	}

	return parseTime("expires", value)
}

// withProps is two sets of schema properties as one.
func withProps(a, b map[string]any) map[string]any {
	out := maps.Clone(a)
	maps.Copy(out, b)

	return out
}

// serverHost is the server's address as Proxmox VE's storage takes it: its host, and its port.
func (r *registry) serverHost() (host, port string) {
	u, err := url.Parse(r.pbs.Client.BaseURL)
	if err != nil {
		return "", ""
	}

	return u.Hostname(), cmp.Or(u.Port(), "8007")
}

// fingerprint is the server's certificate's, as Proxmox VE's storage takes it, or "" when the token may not see it.
func (r *registry) fingerprint(ctx context.Context) string {
	status, err := client.Record(r.pbs.GetNodesByNodeStatus(ctx, node))
	if err != nil || status.Info == nil {
		return ""
	}

	return strings.ToUpper(status.Info.Fingerprint)
}
