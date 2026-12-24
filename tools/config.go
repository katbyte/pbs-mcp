package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/katbyte/go-kt/httpc"
	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The things the server keeps in its settings, a verify job or a notification target, each with the same five tools: list, get, create, update and
// delete. Their settings go by the server's own names, as get answers them and create and update take them, and each tool's schema has the
// server's own words for each: what one reads is what one writes back.

// kind is one sort of thing the server keeps in its settings.
type kind struct {
	// tool is the tools' prefix (verify_job), noun the thing in words (verify job), and toolset the set its tools are in
	tool, noun, toolset string
	// about says what one is and does, the first words of each tool's description
	about string
	// field is the server's name for what a record is known by (id), and arg the tools' argument for it
	field, arg string
	// named is the name a record carries it under when that is not field: an ACME plugin is made with an id, and read back with a plugin
	named string
	// single is a kind the server has once, with no name, such as its DNS: its tools are _get and _update alone, and its one flavour is built in
	single bool
	// flavours are its types, for a family such as the notification targets; a kind of one type has one, named ""
	flavours []flavour
	// hidden are the settings the server takes and never shows back, such as a password: none is ever answered, and a change says only that one was
	// set
	hidden []string
	// listedBy is the tool that lists them when there is one already, with more in it than the settings; the kind then gets no list tool of its own
	listedBy string
	// noCreate and noDelete leave out tools the server has no call for, or that another tool does better
	noCreate, noDelete bool
}

// flavour is one type of a kind, and the calls that act on it.
type flavour struct {
	// name is the type as the server names it (gotify), and "" for a kind of one type
	name string
	// builtin is a type the server has one of, always: it is changed, never made or removed
	builtin bool
	// create and update are the calls that make and change one, as settings.json names them: "POST /config/verify"
	create, update string
	list           func(ctx context.Context) ([]map[string]any, error)
	get            func(ctx context.Context, key string) (map[string]any, error)
	make           func(ctx context.Context, settings map[string]any) error
	change         func(ctx context.Context, key string, settings map[string]any) error
	remove         func(ctx context.Context, key string) error
}

// flavourOf is a type's calls from the client's methods, each record read into the settings form: by the server's names.
func flavourOf[LR, GR, C, CR, U, UR any](name, create, update string, list func(context.Context) (LR, error), get func(context.Context, string) (GR, error), mk func(context.Context, C) (CR, error), ch func(context.Context, string, U) (UR, error), rm func(context.Context, string) error) flavour {
	return flavour{
		name: name, create: create, update: update,
		list: func(ctx context.Context) ([]map[string]any, error) {
			res, err := list(ctx)
			if err != nil {
				return nil, err
			}

			return recordsOf(answerIn(res))
		},
		get: func(ctx context.Context, key string) (map[string]any, error) {
			res, err := get(ctx, key)
			if err != nil {
				return nil, err
			}

			return client.ToMap(answerIn(res))
		},
		make: func(ctx context.Context, settings map[string]any) error {
			body, err := client.FromMap[C](settings)
			if err != nil {
				return err
			}
			_, err = mk(ctx, body)

			return err
		},
		change: func(ctx context.Context, key string, settings map[string]any) error {
			body, err := client.FromMap[U](settings)
			if err != nil {
				return err
			}
			_, err = ch(ctx, key, body)

			return err
		},
		remove: rm,
	}
}

// builtinOf is a type the server has one of, which is read and changed and never made or removed: its record is listed under name.
func builtinOf[GR, U, UR any](name, update, field string, get func(context.Context) (GR, error), ch func(context.Context, U) (UR, error)) flavour {
	read := func(ctx context.Context) (map[string]any, error) {
		res, err := get(ctx)
		if err != nil {
			return nil, err
		}
		row, err := client.ToMap(answerIn(res))
		if err != nil {
			return nil, err
		}
		row[field] = name

		return row, nil
	}

	return flavour{
		name: name, update: update, builtin: true,
		list: func(ctx context.Context) ([]map[string]any, error) {
			row, err := read(ctx)
			if err != nil {
				return nil, err
			}

			return []map[string]any{row}, nil
		},
		get: func(ctx context.Context, _ string) (map[string]any, error) { return read(ctx) },
		change: func(ctx context.Context, _ string, settings map[string]any) error {
			body, err := client.FromMap[U](settings)
			if err != nil {
				return err
			}
			_, err = ch(ctx, body)

			return err
		},
	}
}

// removing is a client's delete method with its options left out, as a kind removes a record.
func removing[R, O any](rm func(context.Context, string, ...O) (R, error)) func(context.Context, string) error {
	return func(ctx context.Context, key string) error {
		_, err := rm(ctx, key)

		return err
	}
}

// removingPlain is removing for a delete method that takes no options.
func removingPlain[R any](rm func(context.Context, string) (R, error)) func(context.Context, string) error {
	return func(ctx context.Context, key string) error {
		_, err := rm(ctx, key)

		return err
	}
}

// listing is a client's list method with its options left out.
func listing[R, O any](list func(context.Context, ...O) (R, error)) func(context.Context) (R, error) {
	return func(ctx context.Context) (R, error) { return list(ctx) }
}

// getting is a client's get method with its options left out.
func getting[R, O any](get func(context.Context, string, ...O) (R, error)) func(context.Context, string) (R, error) {
	return func(ctx context.Context, key string) (R, error) { return get(ctx, key) }
}

// answerIn is what a client's response holds: every response has the answer it read as its Answer.
func answerIn(res any) any {
	v := reflect.ValueOf(res)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}

	return v.FieldByName("Answer").Interface()
}

// recordsOf is a list of records in the settings form.
func recordsOf(list any) ([]map[string]any, error) {
	v := reflect.ValueOf(list)
	out := make([]map[string]any, 0, v.Len())
	for i := range v.Len() {
		m, err := client.ToMap(v.Index(i).Interface())
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}

	return out, nil
}

// answer is a record as a tool answers it: less what the server never shows, and less its digest, which only says which version of the file it
// was read from.
func (k kind) answer(row map[string]any, flavour string) map[string]any {
	out := maps.Clone(row)
	maps.DeleteFunc(out, func(name string, _ any) bool {
		return name == "digest" || slices.Contains(k.hidden, name) || httpc.SecretName(name)
	})
	if flavour != "" {
		out["type"] = flavour
	}

	// the server leaves a switch out when it is at its default, and one on unless set must not read as off
	if f := k.flavourNamed(flavour); f.update != "" {
		for name, s := range settingsOf(f.update) {
			if _, there := out[name]; !there && s.Type == "boolean" && s.Default != nil {
				out[name] = s.Default
			}
		}
	}

	return out
}

// the is one record named in a sentence: the verify job verify-all, or for a kind the server has once, the DNS.
func (k kind) the(key string) string {
	if k.single {
		return "the " + k.noun
	}

	return "the " + k.noun + " " + key
}

// a is the noun with its article: a verify job, an ACME plugin, an S3 endpoint, a user.
func (k kind) a() string {
	if strings.ContainsRune("AEIOaeio", rune(k.noun[0])) || strings.HasPrefix(k.noun, "S3") {
		return "an " + k.noun
	}

	return "a " + k.noun
}

// keyOf is what a record is known by.
func (k kind) keyOf(row map[string]any) string {
	if s, ok := row[cmp.Or(k.named, k.field)].(string); ok {
		return s
	}

	return ""
}

// all is every record of the kind, of each type, sorted by what each is known by.
func (k kind) all(ctx context.Context) ([]map[string]any, error) {
	var out []map[string]any
	for _, f := range k.flavours {
		rows, err := f.list(ctx)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			out = append(out, k.answer(row, f.name))
		}
	}
	slices.SortFunc(out, func(a, b map[string]any) int { return cmp.Compare(k.keyOf(a), k.keyOf(b)) })

	return out, nil
}

// find is the record known by key, and its type, refused with the names there are when there is none.
func (k kind) find(ctx context.Context, key string) (map[string]any, flavour, error) {
	if key == "" {
		return nil, flavour{}, fmt.Errorf("%s is required: the %s's name, as %s gives it", k.arg, k.noun, k.lister())
	}

	all, err := k.all(ctx)
	if err != nil {
		return nil, flavour{}, err
	}
	i := slices.IndexFunc(all, func(row map[string]any) bool { return k.keyOf(row) == key })
	if i < 0 {
		known := make([]string, 0, len(all))
		for _, row := range all {
			known = append(known, k.keyOf(row))
		}
		if len(known) == 0 {
			return nil, flavour{}, fmt.Errorf("there is no %s %q: there are none the token may see", k.noun, key)
		}

		return nil, flavour{}, fmt.Errorf("there is no %s %q: there are %s", k.noun, key, strings.Join(known, ", "))
	}

	f := k.flavours[0]
	if t, ok := all[i]["type"].(string); ok && len(k.flavours) > 1 {
		f = k.flavourNamed(t)
	}
	row, err := f.get(ctx, key)
	if err != nil {
		return nil, flavour{}, err
	}

	return k.answer(row, f.name), f, nil
}

// flavourNamed is the type of that name; one there is not is the first, which a family's create refuses before it gets here.
func (k kind) flavourNamed(name string) flavour {
	for _, f := range k.flavours {
		if f.name == name {
			return f
		}
	}

	return k.flavours[0]
}

// made are the types a create makes: every one but those built in.
func (k kind) made() []string {
	var out []string
	for _, f := range k.flavours {
		if !f.builtin {
			out = append(out, f.name)
		}
	}

	return out
}

// lister is the tool that lists the kind.
func (k kind) lister() string {
	return cmp.Or(k.listedBy, k.tool+"_list")
}

// orList is names as words: a, b or c.
func orList(all []string) string {
	switch len(all) {
	case 0:
		return ""
	case 1:
		return all[0]
	}

	return strings.Join(all[:len(all)-1], ", ") + " or " + all[len(all)-1]
}

// configListOut is every record of a kind, a page at a time.
type configListOut struct {
	Items []map[string]any `json:"items" jsonschema:"each one's settings, by the server's names for them, as update takes them; type says which kind it is in a family"`
	mcpregistry.PageOut
}

// configGetOut is one record.
type configGetOut struct {
	Settings map[string]any `json:"settings" jsonschema:"its settings, by the server's names for them, as update takes them; a setting left out has its default"`
}

// configChangeOut is what a create or update answers.
type configChangeOut struct {
	changed
	Settings map[string]any `json:"settings,omitempty" jsonschema:"its settings once changed, as the server reads them back; absent on a dry run"`
}

// The inputs of the five tools, by what the kind is known by: the argument is the one the other tools take for it, id for a job as verify_job_run
// takes it. Each tool's schema is built from the server's description of its call (configSchema), so these only read the arguments.

// keyed is a tool's input that names one record.
type keyed interface{ named() string }

// writeArgs are what a create or update takes beside the name.
type writeArgs struct {
	Type     string         `json:"type,omitempty"`
	Settings map[string]any `json:"settings,omitempty"`
	Unset    []string       `json:"unset,omitempty"`
	DryRun   bool           `json:"dry_run,omitempty"`
}

// writing is a create's or update's input.
type writing interface {
	keyed
	args() writeArgs
}

func (w writeArgs) args() writeArgs { return w }

type (
	idGet struct {
		ID string `json:"id"`
	}
	idDelete struct {
		ID      string `json:"id"`
		Confirm bool   `json:"confirm,omitempty"`
	}
	idWrite struct {
		ID string `json:"id"`
		writeArgs
	}
	nameGet struct {
		Name string `json:"name"`
	}
	nameDelete struct {
		Name    string `json:"name"`
		Confirm bool   `json:"confirm,omitempty"`
	}
	nameWrite struct {
		Name string `json:"name"`
		writeArgs
	}
	datastoreGet struct {
		Datastore string `json:"datastore"`
	}
	datastoreWrite struct {
		Datastore string `json:"datastore"`
		writeArgs
	}
	realmGet struct {
		Realm string `json:"realm"`
	}
	realmDelete struct {
		Realm   string `json:"realm"`
		Confirm bool   `json:"confirm,omitempty"`
	}
	realmWrite struct {
		Realm string `json:"realm"`
		writeArgs
	}
	userGet struct {
		User string `json:"user"`
	}
	userDelete struct {
		User    string `json:"user"`
		Confirm bool   `json:"confirm,omitempty"`
	}
	userWrite struct {
		User string `json:"user"`
		writeArgs
	}
)

func (in idGet) named() string          { return in.ID }
func (in idDelete) named() string       { return in.ID }
func (in idWrite) named() string        { return in.ID }
func (in nameGet) named() string        { return in.Name }
func (in nameDelete) named() string     { return in.Name }
func (in nameWrite) named() string      { return in.Name }
func (in datastoreGet) named() string   { return in.Datastore }
func (in datastoreWrite) named() string { return in.Datastore }
func (in realmGet) named() string       { return in.Realm }
func (in realmDelete) named() string    { return in.Realm }
func (in realmWrite) named() string     { return in.Realm }
func (in userGet) named() string        { return in.User }
func (in userDelete) named() string     { return in.User }
func (in userWrite) named() string      { return in.User }

// confirming is a delete's input.
type confirming interface {
	keyed
	confirmed() bool
}

func (in idDelete) confirmed() bool    { return in.Confirm }
func (in nameDelete) confirmed() bool  { return in.Confirm }
func (in realmDelete) confirmed() bool { return in.Confirm }
func (in userDelete) confirmed() bool  { return in.Confirm }

// addKind queues a kind's tools, with the inputs that name it by its argument.
func addKind[G keyed, W writing, D confirming](r *registry, k kind) {
	if k.listedBy == "" {
		add(r, readTool, &mcp.Tool{
			Name:        k.tool + "_list",
			Description: fmt.Sprintf("List every %s, with its settings. %s %s_get reads one.", k.noun, k.about, k.tool),
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpregistry.PageIn) (*mcp.CallToolResult, configListOut, error) {
			all, err := k.all(ctx)
			if err != nil {
				return nil, configListOut{}, err
			}
			out := configListOut{}
			out.Items, out.PageOut = mcpregistry.Page(all, in)

			return nil, out, nil
		})
	}

	add(r, readTool, &mcp.Tool{
		Name:        k.tool + "_get",
		Description: fmt.Sprintf("Read %s's settings, by the server's names for them, as %s_update takes them. %s", k.a(), k.tool, k.about),
		InputSchema: k.keySchema(false),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in G) (*mcp.CallToolResult, configGetOut, error) {
		row, _, err := k.find(ctx, in.named())
		if err != nil {
			return nil, configGetOut{}, err
		}

		return nil, configGetOut{Settings: row}, nil
	})

	if !k.noCreate {
		add(r, writeTool, &mcp.Tool{
			Name:        k.tool + "_create",
			Description: fmt.Sprintf("Make %s. %s settings take the server's own names, as %s_get answers them. dry_run says what would be made.", k.a(), k.about, k.tool),
			InputSchema: k.createSchema(),
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in W) (*mcp.CallToolResult, configChangeOut, error) {
			out, err := k.create(ctx, in.named(), in.args())
			if err != nil {
				return nil, configChangeOut{}, err
			}

			return nil, out, nil
		})
	}

	add(r, writeTool, &mcp.Tool{
		Name:        k.tool + "_update",
		Description: fmt.Sprintf("Change %s's settings: only those given change, and unset puts others back to their defaults. %s dry_run says what would change.", k.a(), k.about),
		InputSchema: k.updateSchema(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in W) (*mcp.CallToolResult, configChangeOut, error) {
		out, err := k.update(ctx, in.named(), in.args())
		if err != nil {
			return nil, configChangeOut{}, err
		}

		return nil, out, nil
	})

	if !k.noDelete {
		add(r, deleteTool, &mcp.Tool{
			Name:        k.tool + "_delete",
			Description: fmt.Sprintf("Remove %s. Without confirm it says what would go and removes nothing.", k.a()),
			InputSchema: k.keySchema(true),
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in D) (*mcp.CallToolResult, removal, error) {
			out, err := k.delete(ctx, in.named(), in.confirmed())
			if err != nil {
				return nil, removal{}, err
			}

			return nil, out, nil
		})
	}
}

// singleWrite is the input of a kind the server has once: what to change, with nothing to name it.
type singleWrite struct {
	Settings map[string]any `json:"settings,omitempty"`
	Unset    []string       `json:"unset,omitempty"`
	DryRun   bool           `json:"dry_run,omitempty"`
}

// addSingle queues the tools of a kind the server has once: one to read it, and one to change it.
func addSingle(r *registry, k kind) {
	key := k.flavours[0].name
	add(r, readTool, &mcp.Tool{
		Name:        k.tool + "_get",
		Description: fmt.Sprintf("Read the settings of %s, by the server's names for them, as %s_update takes them. %s", k.the(key), k.tool, k.about),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, configGetOut, error) {
		row, _, err := k.find(ctx, key)
		if err != nil {
			return nil, configGetOut{}, err
		}
		delete(row, k.field)

		return nil, configGetOut{Settings: row}, nil
	})
	add(r, writeTool, &mcp.Tool{
		Name:        k.tool + "_update",
		Description: fmt.Sprintf("Change the settings of %s: only those given change, and unset puts others back to their defaults. %s dry_run says what would change.", k.the(key), k.about),
		InputSchema: k.updateSchema(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in singleWrite) (*mcp.CallToolResult, configChangeOut, error) {
		out, err := k.update(ctx, key, writeArgs{Settings: in.Settings, Unset: in.Unset, DryRun: in.DryRun})
		if err != nil {
			return nil, configChangeOut{}, err
		}
		delete(out.Settings, k.field)

		return nil, out, nil
	})
}

// create makes a record, or says what it would make.
func (k kind) create(ctx context.Context, key string, in writeArgs) (configChangeOut, error) {
	if key == "" {
		return configChangeOut{}, fmt.Errorf("%s is required: the new %s's name", k.arg, k.noun)
	}
	f := k.flavours[0]
	if len(k.flavours) > 1 {
		if !slices.Contains(k.made(), in.Type) {
			return configChangeOut{}, fmt.Errorf("type must be %s, not %q", orList(k.made()), in.Type)
		}
		f = k.flavourNamed(in.Type)
	}
	if len(in.Unset) > 0 {
		return configChangeOut{}, errors.New("unset is for an update: a new one has every setting it is not given at its default")
	}

	all, err := k.all(ctx)
	if err != nil {
		return configChangeOut{}, err
	}
	if slices.ContainsFunc(all, func(row map[string]any) bool { return k.keyOf(row) == key }) {
		return configChangeOut{}, fmt.Errorf("there is %s %q already: %s_update changes it", k.a(), key, k.tool)
	}

	settings := maps.Clone(in.Settings)
	if settings == nil {
		settings = map[string]any{}
	}
	settings[k.field] = key
	known := settingsOf(f.create)
	if err := k.check(settings, known, f.name); err != nil {
		return configChangeOut{}, err
	}

	out := configChangeOut{Changes: []string{}, DryRun: in.DryRun}
	out.did("would make the %s %s%s", "made the %s %s%s", k.noun, key, k.with(in.Settings))
	if in.DryRun {
		return out, nil
	}

	if err := f.make(ctx, settings); err != nil {
		return configChangeOut{}, fmt.Errorf("%s was not made: %w", k.the(key), err)
	}
	row, err := f.get(ctx, key)
	if err != nil {
		return configChangeOut{}, fmt.Errorf("%s was made, and reading it back failed: %w", k.the(key), err)
	}
	out.Settings = k.answer(row, f.name)

	return out, nil
}

// update changes a record, or says what it would change.
func (k kind) update(ctx context.Context, key string, in writeArgs) (configChangeOut, error) {
	row, f, err := k.find(ctx, key)
	if err != nil {
		return configChangeOut{}, err
	}
	if in.Type != "" && in.Type != f.name {
		return configChangeOut{}, fmt.Errorf("%s is of type %s, not %s: a type is not changed, so make a new one", k.the(key), cmp.Or(f.name, "none"), in.Type)
	}
	if len(in.Settings) == 0 && len(in.Unset) == 0 {
		return configChangeOut{}, errors.New("nothing to change: give settings to change, or unset to put back to their defaults")
	}

	known := settingsOf(f.update, "delete", k.field)
	if err := k.check(in.Settings, known, f.name); err != nil {
		return configChangeOut{}, err
	}
	unsettable := settingsOf(f.update)["delete"]
	for _, name := range in.Unset {
		if unsettable.Items == nil || !slices.Contains(unsettable.Items.Enum, name) {
			return configChangeOut{}, fmt.Errorf("%q cannot be unset: those that can are %s", name, orList(unsettableNames(unsettable)))
		}
		if _, both := in.Settings[name]; both {
			return configChangeOut{}, fmt.Errorf("%s is both set and unset", name)
		}
	}

	out := configChangeOut{Changes: []string{}, DryRun: in.DryRun}
	for _, name := range slices.Sorted(maps.Keys(in.Settings)) {
		was, now := row[name], in.Settings[name]
		switch {
		case slices.Contains(k.hidden, name) || httpc.SecretName(name):
			out.did("would set %s anew", "set %s anew", name)
		case fmt.Sprint(was) == fmt.Sprint(now):
		case was == nil:
			out.did("would set %s to %v", "set %s to %v", name, shown(now))
		default:
			out.did("would change %s from %v to %v", "changed %s from %v to %v", name, shown(was), shown(now))
		}
	}
	for _, name := range in.Unset {
		if was, ok := row[name]; ok && fmt.Sprint(was) != fmt.Sprint(settingsOf(f.update)[name].Default) {
			out.did("would put %s back to its default from %v", "put %s back to its default from %v", name, shown(was))
		}
	}
	if len(out.Changes) == 0 {
		out.noted("%s has these settings already", k.the(key))

		return out, nil
	}
	if in.DryRun {
		return out, nil
	}

	body := maps.Clone(in.Settings)
	if body == nil {
		body = map[string]any{}
	}
	if len(in.Unset) > 0 {
		body["delete"] = in.Unset
	}
	if err := f.change(ctx, key, body); err != nil {
		return configChangeOut{}, fmt.Errorf("%s was not changed: %w", k.the(key), err)
	}
	after, err := f.get(ctx, key)
	if err != nil {
		return configChangeOut{}, fmt.Errorf("%s was changed, and reading it back failed: %w", k.the(key), err)
	}
	out.Settings = k.answer(after, f.name)

	return out, nil
}

// delete removes a record when confirmed, and says what would go otherwise.
func (k kind) delete(ctx context.Context, key string, confirm bool) (removal, error) {
	_, f, err := k.find(ctx, key)
	if err != nil {
		return removal{}, err
	}
	if f.builtin {
		return removal{}, fmt.Errorf("%s is built in, and is never removed: %s_update changes it", k.the(key), k.tool)
	}

	out := removal{}
	out.goes("%s and its settings", k.the(key))
	if !confirm {
		out.Note = "nothing was removed: call again with confirm to remove it"

		return out, nil
	}
	if err := f.remove(ctx, key); err != nil {
		return removal{}, fmt.Errorf("%s was not removed: %w", k.the(key), err)
	}
	out.done()

	return out, nil
}

// check refuses a setting the call does not take, before anything is sent: the schema has already held each to its kind and allowed values.
func (k kind) check(settings map[string]any, known map[string]setting, flavour string) error {
	for _, name := range slices.Sorted(maps.Keys(settings)) {
		if name == k.field {
			continue
		}
		if _, ok := known[name]; !ok {
			if flavour != "" {
				return fmt.Errorf("%s of type %s has no setting %q: it has %s", k.a(), flavour, name, names(known))
			}

			return fmt.Errorf("%s has no setting %q: it has %s", k.a(), name, names(known))
		}
	}

	return nil
}

// with is the settings a create was given, in words, the hidden ones only named.
func (k kind) with(settings map[string]any) string {
	if len(settings) == 0 {
		return ", every setting at its default"
	}

	var said []string
	for _, name := range slices.Sorted(maps.Keys(settings)) {
		if slices.Contains(k.hidden, name) || httpc.SecretName(name) {
			said = append(said, name+" set")

			continue
		}
		said = append(said, fmt.Sprintf("%s %v", name, shown(settings[name])))
	}

	return ": " + strings.Join(said, ", ")
}

// shown is a setting's value as a change says it: text quoted, so an empty one shows.
func shown(v any) string {
	if s, ok := v.(string); ok {
		return fmt.Sprintf("%q", s)
	}

	return fmt.Sprint(v)
}

// unsettableNames are the settings an update can put back to their defaults.
func unsettableNames(s setting) []string {
	if s.Items == nil {
		return nil
	}

	return s.Items.Enum
}

// keySchema is the input of a get or a delete: the name alone, and confirm for a delete.
func (k kind) keySchema(confirm bool) map[string]any {
	props := map[string]any{k.arg: map[string]any{"type": "string", "description": fmt.Sprintf("the %s's name, as %s gives it", k.noun, k.lister())}}
	if confirm {
		props["confirm"] = map[string]any{"type": "boolean", "description": "remove it: without this nothing is removed, and the answer says what would go"}
	}

	return map[string]any{"type": "object", "properties": props, "required": []string{k.arg}, "additionalProperties": false}
}

// createSchema is a create's input: the name, the type for a family, and the settings its call takes.
func (k kind) createSchema() map[string]any {
	props := map[string]any{
		k.arg:      map[string]any{"type": "string", "description": "the new " + k.noun + "'s name"},
		"settings": schemaOf(k.settings(func(f flavour) string { return f.create }, true, false), "its settings, by the server's names for them; one left out has its default"),
		"dry_run":  map[string]any{"type": "boolean", "description": "say what would be made, and make nothing"},
	}
	required := []string{k.arg}
	if settings, ok := props["settings"].(map[string]any); ok && settings["required"] != nil {
		required = append(required, "settings")
	}
	if len(k.flavours) > 1 {
		props["type"] = map[string]any{"type": "string", "enum": k.made(), "description": "which kind of " + k.noun + " it is; a setting some types take says which"}
		required = append(required, "type")
	}

	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}

// updateSchema is an update's input: the name, the settings to change, and those to put back to their defaults.
func (k kind) updateSchema() map[string]any {
	unset := map[string]bool{}
	for _, f := range k.flavours {
		for _, name := range unsettableNames(settingsOf(f.update)["delete"]) {
			unset[name] = true
		}
	}

	props := map[string]any{
		k.arg:      map[string]any{"type": "string", "description": fmt.Sprintf("the %s's name, as %s gives it", k.noun, k.lister())},
		"settings": schemaOf(k.settings(func(f flavour) string { return f.update }, false, true), "the settings to change, by the server's names for them; those left out stay as they are"),
		"dry_run":  map[string]any{"type": "boolean", "description": "say what would change, and change nothing"},
	}
	if len(unset) > 0 {
		props["unset"] = map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": slices.Sorted(maps.Keys(unset))}, "description": "settings to put back to their defaults"}
	}
	if k.single {
		delete(props, k.arg)

		return map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	}

	return map[string]any{"type": "object", "properties": props, "required": []string{k.arg}, "additionalProperties": false}
}

// settings are the settings each type's call takes, as one: a setting only some types take says which, and one is needed only when every type needs
// it and the call is a create.
func (k kind) settings(call func(flavour) string, create, builtin bool) map[string]setting {
	out := map[string]setting{}
	takers := map[string][]string{}
	needers := map[string]int{}
	types := 0
	for _, f := range k.flavours {
		if f.builtin && !builtin {
			continue
		}
		types++
		for name, s := range settingsOf(call(f), "delete", k.field) {
			takers[name] = append(takers[name], f.name)
			if s.Required {
				needers[name]++
			}
			if _, ok := out[name]; !ok {
				out[name] = s
			}
		}
	}

	for name, s := range out {
		s.Required = create && needers[name] == types
		if types > 1 && len(takers[name]) < types {
			s.Description = strings.TrimSpace(fmt.Sprintf("%s (%s only)", s.Description, orList(takers[name])))
		}
		out[name] = s
	}

	return out
}

// registerConfigTools queues every kind's tools.
func registerConfigTools(r *registry) {
	for _, k := range r.kinds() {
		if k.single {
			addSingle(r, k)

			continue
		}
		switch k.arg {
		case "id":
			addKind[idGet, idWrite, idDelete](r, k)
		case "name":
			addKind[nameGet, nameWrite, nameDelete](r, k)
		case "datastore":
			// a datastore is removed by datastore_delete, which says what becomes of its backups, so this delete is never queued
			addKind[datastoreGet, datastoreWrite, idDelete](r, k)
		case "realm":
			addKind[realmGet, realmWrite, realmDelete](r, k)
		case "user":
			addKind[userGet, userWrite, userDelete](r, k)
		default:
			panic(fmt.Sprintf("the %s kind is named by %q, which no input takes", k.tool, k.arg))
		}
	}
}

// kindTools are the tools of every kind, by toolset, and their hints: a create only adds, and an update made again changes nothing more.
func kindTools() (sets map[string][]string, hints map[string]mcpregistry.Hints) {
	sets, hints = map[string][]string{}, map[string]mcpregistry.Hints{}
	for _, k := range (&registry{pbs: &pbs.Client{}}).kinds() {
		if k.single {
			sets[k.toolset] = append(sets[k.toolset], k.tool+"_get", k.tool+"_update")
			hints[k.tool+"_update"] = mcpregistry.Hints{Idempotent: true}

			continue
		}
		if k.listedBy == "" {
			sets[k.toolset] = append(sets[k.toolset], k.tool+"_list")
		}
		sets[k.toolset] = append(sets[k.toolset], k.tool+"_get")
		if !k.noCreate {
			sets[k.toolset] = append(sets[k.toolset], k.tool+"_create")
			hints[k.tool+"_create"] = mcpregistry.Hints{Additive: true}
		}
		sets[k.toolset] = append(sets[k.toolset], k.tool+"_update")
		hints[k.tool+"_update"] = mcpregistry.Hints{Idempotent: true}
		if !k.noDelete {
			sets[k.toolset] = append(sets[k.toolset], k.tool+"_delete")
		}
	}

	return sets, hints
}
