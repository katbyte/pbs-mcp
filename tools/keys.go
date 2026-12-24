package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The keys the server encrypts backups with as it pushes them to another server, and decrypts them with as it pulls them back.

// encryptionKey is one of the server's encryption keys, and the sync jobs that use it.
type encryptionKey struct {
	ID          string   `json:"id"`
	Fingerprint string   `json:"fingerprint"`
	Created     string   `json:"created"               jsonschema:"when it was made, in RFC 3339"`
	Archived    bool     `json:"archived"              jsonschema:"whether it is archived: kept to decrypt what it encrypted, and used to encrypt nothing more"`
	ArchivedAt  string   `json:"archived_at,omitempty" jsonschema:"when it was archived, in RFC 3339"`
	Password    bool     `json:"password"              jsonschema:"whether it is kept behind a password"`
	UsedBy      []string `json:"used_by,omitempty"     jsonschema:"the sync jobs that encrypt with it"`
}

// encryptionKeys is every key the server has, archived ones too, by ID.
func (r *registry) encryptionKeys(ctx context.Context) ([]encryptionKey, error) {
	res, err := r.pbs.GetConfigEncryptionKeys(ctx, pbs.GetConfigEncryptionKeysOptions{IncludeArchived: new(true)})
	if err != nil {
		return nil, fmt.Errorf("listing the encryption keys: %w", err)
	}
	jobs, err := r.pbs.GetConfigSync(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing the sync jobs: %w", err)
	}

	keys := make([]encryptionKey, 0, len(res.Answer))
	for _, k := range res.Answer {
		key := encryptionKey{ID: k.Id, Fingerprint: k.Fingerprint, Created: unix(k.Created), Archived: k.ArchivedAt > 0, Password: k.Kdf != "" && k.Kdf != "none"}
		if k.ArchivedAt > 0 {
			key.ArchivedAt = unix(k.ArchivedAt)
		}
		for _, j := range jobs.Answer {
			if j.ActiveEncryptionKey == k.Id {
				key.UsedBy = append(key.UsedBy, j.Id)
			}
		}
		slices.Sort(key.UsedBy)
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b encryptionKey) int { return cmp.Compare(a.ID, b.ID) })

	return keys, nil
}

// encryptionKeyNamed is the key with an ID, or an error naming those there are.
func (r *registry) encryptionKeyNamed(ctx context.Context, id string) (encryptionKey, error) {
	keys, err := r.encryptionKeys(ctx)
	if err != nil {
		return encryptionKey{}, err
	}
	ids := make([]string, 0, len(keys))
	for _, k := range keys {
		if k.ID == id {
			return k, nil
		}
		ids = append(ids, k.ID)
	}

	return encryptionKey{}, fmt.Errorf("there is no encryption key %q: there are %s", id, orList(ids))
}

func registerKeyTools(r *registry) {
	type keyListIn struct {
		Archived bool `json:"archived,omitempty" jsonschema:"also the archived keys, kept to decrypt what they encrypted"`
		mcpregistry.PageIn
	}
	type keyListOut struct {
		Keys []encryptionKey `json:"keys" jsonschema:"the keys, by ID"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "encryption_key_list",
		Description: "List the keys the server encrypts backups with as it pushes them to another server, and decrypts them with as it pulls them back: each one's fingerprint, whether it is archived, and the sync jobs that use it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in keyListIn) (*mcp.CallToolResult, keyListOut, error) {
		keys, err := r.encryptionKeys(ctx)
		if err != nil {
			return nil, keyListOut{}, err
		}
		if !in.Archived {
			keys = slices.DeleteFunc(keys, func(k encryptionKey) bool { return k.Archived })
		}
		out := keyListOut{}
		out.Keys, out.PageOut = mcpregistry.Page(keys, in.PageIn)

		return nil, out, nil
	})

	type keyCreateIn struct {
		ID         string `json:"id"                    jsonschema:"what to call it: letters, digits, - and _"`
		KeyFile    string `json:"key_file,omitempty"    jsonschema:"a key file to give the server in place of making a new key, as proxmox-backup-client key create writes one, on the machine this MCP server runs on: it is read there and sent to the server alone"`
		SecretFile string `json:"secret_file,omitempty" jsonschema:"a file to keep a copy of the new key in, on the machine this MCP server runs on: an absolute path to a file that does not exist yet. The key is never put in the answer"`
		DryRun     bool   `json:"dry_run,omitempty"     jsonschema:"say what would be made, and make nothing"`
	}
	type keyCreateOut struct {
		changed
		Fingerprint string `json:"fingerprint,omitempty" jsonschema:"the key's fingerprint, which each backup it encrypts is marked with"`
		SecretFile  string `json:"secret_file,omitempty" jsonschema:"where the copy of the key was kept"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "encryption_key_create",
		Description: "Make a key for the server to encrypt backups with as it pushes them to another server, or give it one made elsewhere with key_file. secret_file keeps a copy of a new key: without one, backups it encrypts can be read only while this server has it. A sync job, or datastore_sync, then uses it by its ID. dry_run says what would be made.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in keyCreateIn) (*mcp.CallToolResult, keyCreateOut, error) {
		if in.ID == "" {
			return nil, keyCreateOut{}, errors.New("id is required: what to call the key")
		}
		if in.SecretFile != "" {
			if err := checkSecretFile(in.SecretFile); err != nil {
				return nil, keyCreateOut{}, err
			}
		}
		key := ""
		if in.KeyFile != "" {
			text, err := os.ReadFile(in.KeyFile)
			if err != nil {
				return nil, keyCreateOut{}, fmt.Errorf("reading key_file: %w", err)
			}
			key = strings.TrimSpace(string(text))
		}
		if _, err := r.encryptionKeyNamed(ctx, in.ID); err == nil {
			return nil, keyCreateOut{}, fmt.Errorf("there is an encryption key %s already: encryption_key_list gives it", in.ID)
		}

		out := keyCreateOut{Changes: []string{}, DryRun: in.DryRun}
		if key != "" {
			out.did("would give the server the key in %s as the encryption key %s", "gave the server the key in %s as the encryption key %s", in.KeyFile, in.ID)
		} else {
			out.did("would make the encryption key %s", "made the encryption key %s", in.ID)
		}
		if in.DryRun {
			return nil, out, nil
		}

		res, err := r.pbs.PostConfigEncryptionKeys(ctx, pbs.PostConfigEncryptionKeysRequest{Id: in.ID, Key: key})
		if err != nil {
			return nil, keyCreateOut{}, fmt.Errorf("the encryption key %s was not made: %w", in.ID, err)
		}
		if made, err := r.encryptionKeyNamed(ctx, in.ID); err == nil {
			out.Fingerprint = made.Fingerprint
		}
		switch {
		case in.SecretFile != "" && len(res.Answer) > 0:
			kept, err := keepSecret(string(res.Answer), in.SecretFile)
			if err != nil {
				return nil, out, fmt.Errorf("the key was made, and its copy not kept: %w", err)
			}
			out.SecretFile = kept.SecretFile
		case in.SecretFile != "":
			out.noted("the server did not answer with the key, so no copy was kept")
		case key == "":
			out.noted("no copy of the key was kept: backups it encrypts can be read only while this server has it")
		}

		return nil, out, nil
	})

	type keyArchiveIn struct {
		ID     string `json:"id"                jsonschema:"the key, as encryption_key_list names it"`
		Undo   bool   `json:"undo,omitempty"    jsonschema:"bring an archived key back into use"`
		DryRun bool   `json:"dry_run,omitempty" jsonschema:"say what would change, and change nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "encryption_key_archive",
		Description: "Archive one of the server's encryption keys: it is kept to decrypt what it encrypted, and encrypts nothing more. A key a sync job uses cannot be archived. undo brings it back into use. Only an archived key can be removed. dry_run says what would change.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in keyArchiveIn) (*mcp.CallToolResult, changed, error) {
		key, err := r.encryptionKeyNamed(ctx, in.ID)
		if err != nil {
			return nil, changed{}, err
		}

		out := changed{Changes: []string{}, DryRun: in.DryRun}
		if key.Archived != in.Undo {
			out.noted("the encryption key %s is %s already", in.ID, map[bool]string{true: "archived", false: "in use"}[key.Archived])

			return nil, out, nil
		}
		if !in.Undo && len(key.UsedBy) > 0 {
			return nil, changed{}, fmt.Errorf("the encryption key %s is used by the sync jobs %s: give them another key first", in.ID, strings.Join(key.UsedBy, ", "))
		}
		if in.Undo {
			out.did("would bring back the encryption key %s", "brought back the encryption key %s", in.ID)
		} else {
			out.did("would archive the encryption key %s", "archived the encryption key %s", in.ID)
		}
		if in.DryRun {
			return nil, out, nil
		}
		if _, err := r.pbs.PostConfigEncryptionKeysById(ctx, in.ID, pbs.PostConfigEncryptionKeysByIdRequest{}); err != nil {
			return nil, changed{}, fmt.Errorf("the encryption key %s was not changed: %w", in.ID, err)
		}

		return nil, out, nil
	})

	type keyDeleteIn struct {
		ID      string `json:"id"                jsonschema:"the key, as encryption_key_list names it with archived"`
		Confirm bool   `json:"confirm,omitempty" jsonschema:"remove it: without this nothing is removed, and the answer says what would go"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "encryption_key_delete",
		Description: "Remove one of the server's archived encryption keys. Backups it encrypted can no longer be decrypted here, only with a copy kept elsewhere. A key in use must be archived first, with encryption_key_archive. Without confirm it says what would go and removes nothing.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in keyDeleteIn) (*mcp.CallToolResult, removal, error) {
		key, err := r.encryptionKeyNamed(ctx, in.ID)
		if err != nil {
			return nil, removal{}, err
		}
		if !key.Archived {
			return nil, removal{}, fmt.Errorf("the encryption key %s is in use: archive it first with encryption_key_archive", in.ID)
		}

		out := removal{}
		out.goes("the encryption key %s, %s: backups it encrypted can be decrypted only with a copy kept elsewhere", in.ID, key.Fingerprint)
		if !in.Confirm {
			out.Note = "nothing was removed: call again with confirm to remove it"

			return nil, out, nil
		}
		if _, err := r.pbs.DeleteConfigEncryptionKeysById(ctx, in.ID); err != nil {
			return nil, removal{}, fmt.Errorf("the encryption key %s was not removed: %w", in.ID, err)
		}
		out.done()

		return nil, out, nil
	})
}
