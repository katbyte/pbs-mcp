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

// Looking after the server itself: its logs and report, how busy it has been, its network and disks, its services, its packages and where they come
// from, its certificate and its subscription.

// serviceActions are what service_control can do to a service.
var serviceActions = []string{"start", "stop", "restart", "reload"}

func registerSystemTools(r *registry) {
	type logIn struct {
		Since   string `json:"since,omitempty"   jsonschema:"only lines from this time on, in RFC 3339 or as the journal takes it: 2026-12-22 06:00, -1h, today"`
		Until   string `json:"until,omitempty"   jsonschema:"only lines up to this time, as since takes it"`
		Service string `json:"service,omitempty" jsonschema:"one service's lines alone, as service_list names it: proxmox-backup-proxy, say"`
		mcpregistry.PageIn
	}
	type logOut struct {
		Lines []string `json:"lines" jsonschema:"the log's lines, oldest first"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "server_log",
		Description: "Read the server's system log: what its services and the machine said, line by line, oldest first. task_log reads one task's log, and server_access_log who asked the API for what.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in logIn) (*mcp.CallToolResult, logOut, error) {
		page := mcpregistry.PageIn{Limit: cmp.Or(in.Limit, 500), Offset: in.Offset}
		res, err := r.pbs.GetNodesByNodeSyslog(ctx, node, pbs.GetNodesByNodeSyslogOptions{Since: in.Since, Until: in.Until, Service: in.Service, Start: new(int64(page.Offset)), Limit: new(int64(page.Limit))})
		if err != nil {
			return nil, logOut{}, fmt.Errorf("reading the system log: %w", err)
		}
		out := logOut{Lines: make([]string, 0, len(res.Answer))}
		for _, l := range res.Answer {
			if l.T != "-- No entries --" {
				out.Lines = append(out.Lines, l.T)
			}
		}
		// the server says how many lines there are beside its answer, where the client does not read it, so a full page is taken to have more after it
		out.Offset, out.Total = page.Offset, page.Offset+len(res.Answer)
		if len(res.Answer) == page.Limit {
			out.NextOffset = page.Offset + page.Limit
		}

		return nil, out, nil
	})

	type accessIn struct {
		Since     string `json:"since,omitempty"      jsonschema:"only requests from this time on, in RFC 3339"`
		Until     string `json:"until,omitempty"      jsonschema:"only requests up to this time, in RFC 3339"`
		Who       string `json:"who,omitempty"        jsonschema:"only those of a user or token whose name has this in it; a user's take in its tokens"`
		Path      string `json:"path,omitempty"       jsonschema:"only those whose path has this in it: /admin/datastore, say"`
		Client    string `json:"client,omitempty"     jsonschema:"only those from this address"`
		MinStatus int64  `json:"min_status,omitempty" jsonschema:"only those answered with this status or higher: 400 for every refusal"`
		Limit     int64  `json:"limit,omitempty"      jsonschema:"how many, newest first: 100 unless given"`
		Before    string `json:"before,omitempty"     jsonschema:"the next page: those before the cursor an earlier answer gave as next"`
	}
	type request struct {
		Time   string `json:"time"            jsonschema:"when it came, in RFC 3339"`
		Who    string `json:"who,omitempty"   jsonschema:"the user or token that asked; absent when none signed in"`
		Client string `json:"client"          jsonschema:"the address it came from"`
		Method string `json:"method"`
		Path   string `json:"path"            jsonschema:"what it asked for, with the values of its query hidden"`
		Status int64  `json:"status"          jsonschema:"how the server answered: 200 done, 401 not signed in, 403 refused"`
		Agent  string `json:"agent,omitempty" jsonschema:"what it said it was"`
	}
	type accessOut struct {
		Requests []request `json:"requests"       jsonschema:"the requests, newest first"`
		Next     string    `json:"next,omitempty" jsonschema:"the cursor before takes for older ones; absent when there are none"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "server_access_log",
		Description: "List who asked the server's API for what, newest first: each request's time, user or token, address, path and answer. min_status 400 finds every refusal, such as a token without the role it needs or a password tried and refused.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in accessIn) (*mcp.CallToolResult, accessOut, error) {
		opts := pbs.GetNodesByNodeAccessLogOptions{AuthId: in.Who, Path: in.Path, Client: in.Client, Cursor: in.Before, Limit: new(cmp.Or(in.Limit, 100))}
		if in.MinStatus > 0 {
			opts.MinStatus = new(in.MinStatus)
		}
		for name, at := range map[string]struct {
			value string
			to    **int64
		}{"since": {in.Since, &opts.Since}, "until": {in.Until, &opts.Until}} {
			if at.value == "" {
				continue
			}
			t, err := parseTime(name, at.value)
			if err != nil {
				return nil, accessOut{}, err
			}
			*at.to = new(t)
		}
		res, err := r.pbs.GetNodesByNodeAccessLog(ctx, node, opts)
		if err != nil {
			return nil, accessOut{}, fmt.Errorf("reading the access log: %w", err)
		}
		out := accessOut{Requests: []request{}}
		if res.Answer == nil {
			return nil, out, nil
		}
		for _, e := range res.Answer.Entries {
			out.Requests = append(out.Requests, request{Time: unix(e.Time), Who: e.AuthId, Client: e.Client, Method: e.Method, Path: e.Uri, Status: e.Status, Agent: e.UserAgent})
		}
		if !res.Answer.Complete {
			out.Next = res.Answer.NextCursor
		}

		return nil, out, nil
	})

	type reportOut struct {
		Lines []string `json:"lines" jsonschema:"the report, line by line: the commands it ran and what each answered"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "server_report",
		Description: "Read the server's system report, as Proxmox support asks for: its versions, settings files, datastores, disks, network and what its main commands answer, in one long text.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpregistry.PageIn) (*mcp.CallToolResult, reportOut, error) {
		res, err := r.pbs.GetNodesByNodeReport(ctx, node)
		if err != nil {
			return nil, reportOut{}, fmt.Errorf("reading the report: %w", err)
		}
		lines := []string{}
		if res.Answer != nil {
			lines = strings.Split(strings.TrimRight(*res.Answer, "\n"), "\n")
		}
		out := reportOut{}
		out.Lines, out.PageOut = mcpregistry.Page(lines, mcpregistry.PageIn{Limit: cmp.Or(in.Limit, 500), Offset: in.Offset})

		return nil, out, nil
	})

	type statsIn struct {
		Timeframe string `json:"timeframe,omitempty" jsonschema:"how far back: hour, day, week, month, year or decade; day unless given"`
		Peak      bool   `json:"peak,omitempty"      jsonschema:"each point the highest in its stretch of time, not the average"`
	}
	type point struct {
		Time        string  `json:"time"                     jsonschema:"the start of its stretch of time, in RFC 3339"`
		CPU         float64 `json:"cpu"                      jsonschema:"how busy the processors were, from 0 to 1"`
		IOWait      float64 `json:"io_wait"                  jsonschema:"how much of the time they waited for the disks, from 0 to 1"`
		Load        float64 `json:"load"                     jsonschema:"the load average"`
		MemoryUsed  float64 `json:"memory_used_bytes"`
		MemoryTotal float64 `json:"memory_total_bytes"`
		SwapUsed    float64 `json:"swap_used_bytes"`
		NetInBytes  float64 `json:"net_in_bytes_per_second"`
		NetOutBytes float64 `json:"net_out_bytes_per_second"`
		RootUsed    float64 `json:"root_used_bytes"          jsonschema:"how full the system's own disk was"`
		RootTotal   float64 `json:"root_total_bytes"`
	}
	type statsOut struct {
		Points []point `json:"points" jsonschema:"one per stretch of time, oldest first; a stretch the server has nothing for is left out"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "server_stats",
		Description: "Say how busy the server has been over the last hour, day, week, month, year or decade: its processors, memory, network and system disk, as points in time.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in statsIn) (*mcp.CallToolResult, statsOut, error) {
		frame := cmp.Or(in.Timeframe, "day")
		if !slices.Contains([]string{"hour", "day", "week", "month", "year", "decade"}, frame) {
			return nil, statsOut{}, fmt.Errorf("timeframe is hour, day, week, month, year or decade, not %q", frame)
		}
		cf := "AVERAGE"
		if in.Peak {
			cf = "MAX"
		}
		res, err := r.pbs.GetNodesByNodeRrd(ctx, node, pbs.GetNodesByNodeRrdOptions{Timeframe: frame, Cf: cf})
		if err != nil {
			return nil, statsOut{}, fmt.Errorf("reading how busy the server has been: %w", err)
		}
		out := statsOut{Points: []point{}}
		for _, p := range res.Answer {
			if p.Memtotal == 0 && p.Total == 0 {
				continue
			}
			out.Points = append(out.Points, point{Time: unix(p.Time), CPU: p.Cpu, IOWait: p.Iowait, Load: p.Loadavg, MemoryUsed: p.Memused, MemoryTotal: p.Memtotal, SwapUsed: p.Swapused, NetInBytes: p.Netin, NetOutBytes: p.Netout, RootUsed: p.Used, RootTotal: p.Total})
		}

		return nil, out, nil
	})

	type iface struct {
		Name      string   `json:"name"`
		Type      string   `json:"type"               jsonschema:"eth, bridge, bond, vlan, loopback and so on"`
		Active    bool     `json:"active"             jsonschema:"whether it is up now"`
		Autostart bool     `json:"autostart"          jsonschema:"whether it comes up when the server starts"`
		Method    string   `json:"method,omitempty"   jsonschema:"how its IPv4 address is set: static, dhcp, manual"`
		Address   string   `json:"address,omitempty"  jsonschema:"its IPv4 address, with its prefix"`
		Gateway   string   `json:"gateway,omitempty"`
		Address6  string   `json:"address6,omitempty" jsonschema:"its IPv6 address, with its prefix"`
		Gateway6  string   `json:"gateway6,omitempty"`
		MTU       int64    `json:"mtu,omitempty"`
		Ports     []string `json:"ports,omitempty"    jsonschema:"for a bridge or a bond, the interfaces in it"`
		Comment   string   `json:"comment,omitempty"`
	}
	type networkOut struct {
		Interfaces []iface `json:"interfaces" jsonschema:"the network interfaces, by name"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "network_list",
		Description: "List the server's network interfaces: each with its addresses, gateway, whether it is up, and for a bridge or bond what is in it. Changing them is for root on the server itself: the server refuses every API token.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpregistry.PageIn) (*mcp.CallToolResult, networkOut, error) {
		res, err := r.pbs.GetNodesByNodeNetwork(ctx, node)
		if err != nil {
			return nil, networkOut{}, fmt.Errorf("listing the network interfaces: %w", err)
		}
		all := make([]iface, 0, len(res.Answer))
		for _, n := range res.Answer {
			all = append(all, iface{Name: cmp.Or(n.Name, n.Iface), Type: n.Type, Active: n.Active, Autostart: n.Autostart, Method: n.Method, Address: n.Cidr, Gateway: n.Gateway, Address6: n.Cidr6, Gateway6: n.Gateway6, MTU: n.Mtu, Ports: slices.Concat(n.BridgePorts, n.Slaves), Comment: n.Comments})
		}
		slices.SortFunc(all, func(a, b iface) int { return cmp.Compare(a.Name, b.Name) })
		out := networkOut{}
		out.Interfaces, out.PageOut = mcpregistry.Page(all, in)

		return nil, out, nil
	})

	type disk struct {
		Name      string  `json:"name"`
		Path      string  `json:"path"                jsonschema:"its device: /dev/sda"`
		Kind      string  `json:"kind,omitempty"      jsonschema:"hdd, ssd or nvme"`
		Model     string  `json:"model,omitempty"`
		Serial    string  `json:"serial,omitempty"`
		SizeBytes int64   `json:"size_bytes"`
		UsedFor   string  `json:"used_for,omitempty"  jsonschema:"what is on it: unused, partitions, filesystem, zfs, lvm, mounted"`
		Health    string  `json:"health,omitempty"    jsonschema:"what its own checks say: passed, failed or unknown"`
		WearLeft  float64 `json:"wear_left,omitempty" jsonschema:"for an SSD, how much of its life is left, in percent"`
	}
	type disksOut struct {
		Disks []disk `json:"disks" jsonschema:"the disks the server has, by name"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "disk_list",
		Description: "List the server's disks: each one's size, model, what is on it, and what its own health checks say, so a failing disk is found before it takes a datastore with it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpregistry.PageIn) (*mcp.CallToolResult, disksOut, error) {
		res, err := r.pbs.GetNodesByNodeDisksList(ctx, node)
		if err != nil {
			return nil, disksOut{}, fmt.Errorf("listing the disks: %w", err)
		}
		all := make([]disk, 0, len(res.Answer))
		for _, d := range res.Answer {
			all = append(all, disk{Name: d.Name, Path: d.Devpath, Kind: d.DiskType, Model: d.Model, Serial: d.Serial, SizeBytes: d.Size, UsedFor: d.Used, Health: strings.ToLower(d.Status), WearLeft: d.Wearout})
		}
		slices.SortFunc(all, func(a, b disk) int { return cmp.Compare(a.Name, b.Name) })
		out := disksOut{}
		out.Disks, out.PageOut = mcpregistry.Page(all, in)

		return nil, out, nil
	})

	type service struct {
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
		State       string `json:"state"                 jsonschema:"running, stopped, failed and so on"`
		Enabled     string `json:"enabled,omitempty"     jsonschema:"whether it starts with the server: enabled, disabled, static"`
	}
	type servicesOut struct {
		Services []service `json:"services" jsonschema:"the services the server runs, by name"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "service_list",
		Description: "List the services the server runs, such as its API and its proxy, the clock and the mail service: whether each is running and starts with the server. service_control starts, stops or restarts one.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpregistry.PageIn) (*mcp.CallToolResult, servicesOut, error) {
		res, err := r.pbs.GetNodesByNodeServices(ctx, node)
		if err != nil {
			return nil, servicesOut{}, fmt.Errorf("listing the services: %w", err)
		}
		all := make([]service, 0, len(res.Answer))
		for _, s := range res.Answer {
			all = append(all, service{Name: cmp.Or(s.Service, s.Name), Description: s.Desc, State: s.State, Enabled: s.UnitState})
		}
		slices.SortFunc(all, func(a, b service) int { return cmp.Compare(a.Name, b.Name) })
		out := servicesOut{}
		out.Services, out.PageOut = mcpregistry.Page(all, in)

		return nil, out, nil
	})

	type serviceIn struct {
		Service string `json:"service"           jsonschema:"the service, as service_list names it"`
		Action  string `json:"action"            jsonschema:"start, stop, restart or reload"`
		Wait    int    `json:"wait,omitempty"    jsonschema:"seconds to wait for it to finish, 120 unless given and 600 at most; less than 0 answers once it has started"`
		DryRun  bool   `json:"dry_run,omitempty" jsonschema:"say what would be done, and do nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "service_control",
		Description: "Start, stop, restart or reload one of the server's services. Stopping proxmox-backup-proxy cuts off every backup client and this MCP server too, until the server is restarted by hand; restarting it, or reloading it, is how a changed setting takes. dry_run says what would be done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in serviceIn) (*mcp.CallToolResult, taskOut, error) {
		if in.Service == "" || !slices.Contains(serviceActions, in.Action) {
			return nil, taskOut{}, fmt.Errorf("service and action are required: a service as service_list names it, and one of %s", orList(serviceActions))
		}
		out := taskOut{Changes: []string{}, DryRun: in.DryRun}
		verb := map[string]string{"start": "started", "stop": "stopped", "restart": "restarted", "reload": "reloaded"}[in.Action]
		out.did("would "+in.Action+" %s", verb+" %s", in.Service)
		if in.Action == "stop" && in.Service == "proxmox-backup-proxy" {
			out.noted("stopping proxmox-backup-proxy cuts off every backup client and this MCP server, until the server is restarted by hand")
		}
		if in.DryRun {
			return nil, out, nil
		}

		var upid *string
		var err error
		switch in.Action {
		case "start":
			res, e := r.pbs.PostNodesByNodeServicesByServiceStart(ctx, node, in.Service)
			upid, err = res.Answer, e
		case "stop":
			res, e := r.pbs.PostNodesByNodeServicesByServiceStop(ctx, node, in.Service)
			upid, err = res.Answer, e
		case "restart":
			res, e := r.pbs.PostNodesByNodeServicesByServiceRestart(ctx, node, in.Service)
			upid, err = res.Answer, e
		default:
			res, e := r.pbs.PostNodesByNodeServicesByServiceReload(ctx, node, in.Service)
			upid, err = res.Answer, e
		}
		if out.Task, err = r.followed(ctx, &out.changed, fmt.Sprintf("%s %s", strings.TrimSuffix(verb, "ed")+"ing", in.Service), upid, err, in.Wait); err != nil {
			return nil, taskOut{}, err
		}

		return nil, out, nil
	})

	type aptListIn struct {
		Updates bool `json:"updates,omitempty" jsonschema:"the packages an upgrade would bring, as the last apt_refresh found them; the Proxmox packages and their versions without it"`
		mcpregistry.PageIn
	}
	type pkg struct {
		Package string `json:"package"`
		Version string `json:"version"          jsonschema:"the version installed, or for an update the one it brings"`
		Was     string `json:"was,omitempty"    jsonschema:"for an update, the version installed now"`
		Origin  string `json:"origin,omitempty" jsonschema:"where it comes from: Proxmox, Debian"`
		Note    string `json:"note,omitempty"   jsonschema:"what more the server says of it, such as the kernel it runs"`
		Title   string `json:"title,omitempty"`
	}
	type aptListOut struct {
		Packages []pkg `json:"packages" jsonschema:"the packages, by name"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "apt_list",
		Description: "List the server's packages: the Proxmox ones and their versions, or with updates, what an upgrade would bring as of the last apt_refresh. An upgrade itself is run on the server, not through the API.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in aptListIn) (*mcp.CallToolResult, aptListOut, error) {
		var all []pkg
		if in.Updates {
			res, err := r.pbs.GetNodesByNodeAptUpdate(ctx, node)
			if err != nil {
				return nil, aptListOut{}, fmt.Errorf("listing the updates: %w", err)
			}
			for _, p := range res.Answer {
				all = append(all, pkg{Package: p.Package, Version: p.Version, Was: p.OldVersion, Origin: p.Origin, Title: p.Title})
			}
		} else {
			res, err := r.pbs.GetNodesByNodeAptVersions(ctx, node)
			if err != nil {
				return nil, aptListOut{}, fmt.Errorf("listing the packages: %w", err)
			}
			for _, p := range res.Answer {
				all = append(all, pkg{Package: p.Package, Version: orNothing(p.Version, "unknown"), Origin: unknownless(p.Origin), Note: p.ExtraInfo, Title: unknownless(p.Title)})
			}
		}
		slices.SortStableFunc(all, func(a, b pkg) int { return cmp.Compare(a.Package, b.Package) })
		out := aptListOut{}
		out.Packages, out.PageOut = mcpregistry.Page(orEmpty(all), in.PageIn)

		return nil, out, nil
	})

	type aptRefreshIn struct {
		Notify bool `json:"notify,omitempty" jsonschema:"also mail root@pam's address when there are new updates"`
		Wait   int  `json:"wait,omitempty"   jsonschema:"seconds to wait for it to finish, 120 unless given and 600 at most; less than 0 answers once it has started"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "apt_refresh",
		Description: "Fetch the server's package lists afresh from where its repositories point, so apt_list with updates says what an upgrade would bring. It installs nothing.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in aptRefreshIn) (*mcp.CallToolResult, taskOut, error) {
		res, err := r.pbs.PostNodesByNodeAptUpdate(ctx, node, pbs.PostNodesByNodeAptUpdateRequest{Notify: new(in.Notify), Quiet: new(true)})
		out := taskOut{Changes: []string{}}
		if out.Task, err = r.followed(ctx, &out.changed, "fetching the package lists", res.Answer, err, in.Wait); err != nil {
			return nil, taskOut{}, err
		}
		out.did("", "fetched the package lists")

		return nil, out, nil
	})

	type repo struct {
		File    string   `json:"file"              jsonschema:"the file it is in, which apt_repository_set takes"`
		Index   int64    `json:"index"             jsonschema:"where in the file it is, from 0, which apt_repository_set takes"`
		Enabled bool     `json:"enabled"`
		Types   []string `json:"types"             jsonschema:"deb, deb-src"`
		URIs    []string `json:"uris"`
		Suites  []string `json:"suites"            jsonschema:"the Debian release and its parts: trixie, trixie-updates"`
		Parts   []string `json:"components"        jsonschema:"main, contrib, pbs-no-subscription and so on"`
		Comment string   `json:"comment,omitempty"`
	}
	type standardRepo struct {
		Handle      string `json:"handle"      jsonschema:"what apt_repository_add takes: enterprise, no-subscription, test"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Configured  *bool  `json:"configured"  jsonschema:"true when it is set up and enabled, false when set up and disabled, null when not set up at all"`
	}
	type reposOut struct {
		Repositories []repo         `json:"repositories" jsonschema:"every repository the server's package sources have, a page of them"`
		Standard     []standardRepo `json:"standard"     jsonschema:"Proxmox's own repositories, and whether each is set up"`
		Problems     []string       `json:"problems"     jsonschema:"what the server found wrong in its package sources, file by file"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "apt_repository_list",
		Description: "List where the server's packages come from: each repository in its package sources, whether it is enabled, and which of Proxmox's own (enterprise, no-subscription, test) are set up. A server needs one Proxmox repository to get updates.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpregistry.PageIn) (*mcp.CallToolResult, reposOut, error) {
		res, err := r.pbs.GetNodesByNodeAptRepositories(ctx, node)
		if err != nil {
			return nil, reposOut{}, fmt.Errorf("listing the repositories: %w", err)
		}
		out := reposOut{Repositories: []repo{}, Standard: []standardRepo{}, Problems: []string{}}
		if res.Answer == nil {
			return nil, out, nil
		}
		for _, f := range res.Answer.Files {
			for i, rp := range f.Repositories {
				out.Repositories = append(out.Repositories, repo{File: f.Path, Index: int64(i), Enabled: rp.Enabled, Types: rp.Types, URIs: rp.URIs, Suites: rp.Suites, Parts: rp.Components, Comment: strings.TrimSpace(rp.Comment)})
			}
		}
		for _, s := range res.Answer.StandardRepos {
			out.Standard = append(out.Standard, standardRepo{Handle: s.Handle, Name: s.Name, Description: s.Description, Configured: s.Status})
		}
		for _, e := range res.Answer.Errors {
			out.Problems = append(out.Problems, e.Path+": "+e.Error)
		}
		out.Repositories, out.PageOut = mcpregistry.Page(out.Repositories, in)

		return nil, out, nil
	})

	type repoAddIn struct {
		Handle string `json:"handle"            jsonschema:"which of Proxmox's own: enterprise, which needs a subscription; no-subscription; or test"`
		DryRun bool   `json:"dry_run,omitempty" jsonschema:"say what would be added, and add nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "apt_repository_add",
		Description: "Set up one of Proxmox's own repositories for the server's packages, by its handle as apt_repository_list gives it: enterprise, no-subscription or test. One set up already but disabled is enabled. apt_refresh then fetches from it. dry_run says what would be added.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in repoAddIn) (*mcp.CallToolResult, changed, error) {
		res, err := r.pbs.GetNodesByNodeAptRepositories(ctx, node)
		if err != nil {
			return nil, changed{}, fmt.Errorf("listing the repositories: %w", err)
		}
		var handles []string
		var std *pbs.GetNodesByNodeAptRepositoriesAnswerStandardRepos
		if res.Answer != nil {
			for i, s := range res.Answer.StandardRepos {
				handles = append(handles, s.Handle)
				if s.Handle == in.Handle {
					std = &res.Answer.StandardRepos[i]
				}
			}
		}
		if std == nil {
			return nil, changed{}, fmt.Errorf("there is no standard repository %q: there are %s", in.Handle, orList(handles))
		}

		out := changed{Changes: []string{}, DryRun: in.DryRun}
		if std.Status != nil && *std.Status {
			out.noted("the %s repository is set up and enabled already", std.Name)

			return nil, out, nil
		}
		out.did("would set up the %s repository", "set up the %s repository", std.Name)
		if in.DryRun {
			return nil, out, nil
		}
		if _, err := r.pbs.PutNodesByNodeAptRepositories(ctx, node, pbs.PutNodesByNodeAptRepositoriesRequest{Handle: in.Handle, Digest: res.Answer.Digest}); err != nil {
			return nil, changed{}, fmt.Errorf("the %s repository was not set up: %w", std.Name, err)
		}

		return nil, out, nil
	})

	type repoSetIn struct {
		File    string `json:"file"              jsonschema:"the file it is in, as apt_repository_list gives it"`
		Index   int64  `json:"index"             jsonschema:"where in the file it is, as apt_repository_list gives it"`
		Enabled bool   `json:"enabled"           jsonschema:"true to fetch packages from it, false to leave it be"`
		DryRun  bool   `json:"dry_run,omitempty" jsonschema:"say what would change, and change nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "apt_repository_set",
		Description: "Enable or disable one repository of the server's package sources, by its file and place in it as apt_repository_list gives them: to stop fetching from the enterprise repository without a subscription, say. dry_run says what would change.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in repoSetIn) (*mcp.CallToolResult, changed, error) {
		res, err := r.pbs.GetNodesByNodeAptRepositories(ctx, node)
		if err != nil || res.Answer == nil {
			return nil, changed{}, fmt.Errorf("listing the repositories: %w", cmp.Or(err, errors.New("the server answered nothing")))
		}
		var was *pbs.GetNodesByNodeAptRepositoriesAnswerFilesRepositories
		for _, f := range res.Answer.Files {
			if f.Path == in.File && in.Index >= 0 && in.Index < int64(len(f.Repositories)) {
				was = &f.Repositories[in.Index]
			}
		}
		if was == nil {
			return nil, changed{}, fmt.Errorf("there is no repository %d in %s: apt_repository_list gives those there are", in.Index, in.File)
		}

		out := changed{Changes: []string{}, DryRun: in.DryRun}
		what := fmt.Sprintf("%s %s", strings.Join(was.URIs, " "), strings.Join(was.Suites, " "))
		if was.Enabled == in.Enabled {
			out.noted("%s is as asked already", what)

			return nil, out, nil
		}
		action := "disable"
		if in.Enabled {
			action = "enable"
		}
		out.did("would "+action+" %s", action+"d %s", what)
		if in.DryRun {
			return nil, out, nil
		}
		if _, err := r.pbs.PostNodesByNodeAptRepositories(ctx, node, pbs.PostNodesByNodeAptRepositoriesRequest{Path: in.File, Index: in.Index, Enabled: new(in.Enabled), Digest: res.Answer.Digest}); err != nil {
			return nil, changed{}, fmt.Errorf("%s was not changed: %w", what, err)
		}

		return nil, out, nil
	})

	type cert struct {
		File        string   `json:"file"            jsonschema:"proxy.pem is the one the server answers with"`
		Fingerprint string   `json:"fingerprint"     jsonschema:"its SHA-256 fingerprint, as a backup client takes it to trust the server"`
		Subject     string   `json:"subject"`
		Issuer      string   `json:"issuer"          jsonschema:"who signed it: the server itself, or a certificate authority"`
		Names       []string `json:"names,omitempty" jsonschema:"the names and addresses it is good for"`
		NotBefore   string   `json:"not_before"      jsonschema:"when it became good, in RFC 3339"`
		NotAfter    string   `json:"not_after"       jsonschema:"when it stops being good, in RFC 3339"`
		Key         string   `json:"key,omitempty"   jsonschema:"its key's kind and size"`
	}
	type certsOut struct {
		Certificates []cert `json:"certificates" jsonschema:"the server's certificates"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "certificate_list",
		Description: "List the server's certificates: what each is good for, who signed it, when it runs out, and its fingerprint, which a backup client takes to trust the server. A new certificate means a new fingerprint for every client.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpregistry.PageIn) (*mcp.CallToolResult, certsOut, error) {
		res, err := r.pbs.GetNodesByNodeCertificatesInfo(ctx, node)
		if err != nil {
			return nil, certsOut{}, fmt.Errorf("listing the certificates: %w", err)
		}
		all := make([]cert, 0, len(res.Answer))
		for _, c := range res.Answer {
			key := ""
			if c.PublicKeyType != "" {
				key = fmt.Sprintf("%s %d bits", c.PublicKeyType, c.PublicKeyBits)
			}
			all = append(all, cert{File: c.Filename, Fingerprint: strings.ToUpper(c.Fingerprint), Subject: c.Subject, Issuer: c.Issuer, Names: c.San, NotBefore: unix(c.Notbefore), NotAfter: unix(c.Notafter), Key: key})
		}
		out := certsOut{}
		out.Certificates, out.PageOut = mcpregistry.Page(all, in)

		return nil, out, nil
	})

	type certUploadIn struct {
		Certificates string `json:"certificates,omitempty"      jsonschema:"the certificate, and those that signed it, in PEM"`
		File         string `json:"certificates_file,omitempty" jsonschema:"in place of certificates, a file holding them on the machine this MCP server runs on"`
		KeyFile      string `json:"key_file,omitempty"          jsonschema:"a file holding the certificate's private key, in PEM, on the machine this MCP server runs on: it is read there and sent to the server alone, never into the chat. Without it the server's own key is kept, which the certificate must be for"`
		DryRun       bool   `json:"dry_run,omitempty"           jsonschema:"say what would change, and change nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "certificate_upload",
		Description: "Give the server a certificate of its own, such as one a company's certificate authority signed, in place of the one it has. Every backup client that trusts the server by its fingerprint must be given the new one, which the answer says. dry_run says what would change.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in certUploadIn) (*mcp.CallToolResult, changed, error) {
		pem := in.Certificates
		if in.File != "" {
			text, err := os.ReadFile(in.File)
			if err != nil {
				return nil, changed{}, fmt.Errorf("reading certificates_file: %w", err)
			}
			pem = string(text)
		}
		if !strings.Contains(pem, "-----BEGIN CERTIFICATE-----") {
			return nil, changed{}, errors.New("certificates or certificates_file is required: the certificate in PEM, from -----BEGIN CERTIFICATE-----")
		}
		key := ""
		if in.KeyFile != "" {
			text, err := os.ReadFile(in.KeyFile)
			if err != nil {
				return nil, changed{}, fmt.Errorf("reading key_file: %w", err)
			}
			key = string(text)
		}

		out := changed{Changes: []string{}, DryRun: in.DryRun}
		out.did("would give the server the certificate given, in place of the one it has", "gave the server the certificate given, in place of the one it had")
		if in.DryRun {
			return nil, out, nil
		}
		if _, err := r.pbs.PostNodesByNodeCertificatesCustom(ctx, node, pbs.PostNodesByNodeCertificatesCustomRequest{Certificates: pem, Key: key, Force: new(true), Restart: new(true)}); err != nil {
			return nil, changed{}, fmt.Errorf("the certificate was not taken: %w", err)
		}
		if res, err := r.pbs.GetNodesByNodeCertificatesInfo(ctx, node); err == nil {
			for _, c := range res.Answer {
				if c.Filename == "proxy.pem" {
					out.noted("its fingerprint is now %s: give it to every backup client that trusts the server by its fingerprint", strings.ToUpper(c.Fingerprint))
				}
			}
		}

		return nil, out, nil
	})

	type certDeleteIn struct {
		Confirm bool `json:"confirm,omitempty" jsonschema:"remove it: without this nothing is removed, and the answer says what would go"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "certificate_delete",
		Description: "Remove the server's own certificate, uploaded or from ACME, so it makes itself a new one it signs itself. Every backup client that trusts it by its fingerprint must be given the new one, and one that trusted the old certificate's signer no longer trusts the server. Without confirm it says what would go and removes nothing.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in certDeleteIn) (*mcp.CallToolResult, removal, error) {
		res, err := r.pbs.GetNodesByNodeCertificatesInfo(ctx, node)
		if err != nil {
			return nil, removal{}, fmt.Errorf("reading the certificate: %w", err)
		}
		out := removal{}
		for _, c := range res.Answer {
			if c.Filename == "proxy.pem" {
				out.goes("the server's certificate, signed by %s, with the fingerprint %s: it makes itself a new one, with a new fingerprint", c.Issuer, strings.ToUpper(c.Fingerprint))
			}
		}
		if len(out.WouldGo) == 0 {
			out.goes("the server's certificate: it makes itself a new one, with a new fingerprint")
		}
		if !in.Confirm {
			out.Note = "nothing was removed: call again with confirm to remove it"

			return nil, out, nil
		}
		if _, err := r.pbs.DeleteNodesByNodeCertificatesCustom(ctx, node, pbs.DeleteNodesByNodeCertificatesCustomOptions{Restart: new(true)}); err != nil {
			return nil, removal{}, fmt.Errorf("the certificate was not removed: %w", err)
		}
		out.done()
		out.Note = "certificate_list gives the new fingerprint, which every backup client that trusts the server by its fingerprint needs"

		return nil, out, nil
	})

	type subscriptionIn struct {
		Key    string `json:"key"               jsonschema:"the subscription key, as Proxmox gave it: pbsc-0123456789"`
		DryRun bool   `json:"dry_run,omitempty" jsonschema:"say what would change, and change nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "subscription_set",
		Description: "Give the server a subscription key, which Proxmox's servers check, so it may use the enterprise repository. server_info says whether it has one and its state. dry_run says what would change.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in subscriptionIn) (*mcp.CallToolResult, changed, error) {
		if strings.TrimSpace(in.Key) == "" {
			return nil, changed{}, errors.New("key is required: the subscription key Proxmox gave")
		}
		out := changed{Changes: []string{}, DryRun: in.DryRun}
		out.did("would give the server the subscription key, which Proxmox's servers then check", "gave the server the subscription key")
		if in.DryRun {
			return nil, out, nil
		}
		if _, err := r.pbs.PutNodesByNodeSubscription(ctx, node, pbs.PutNodesByNodeSubscriptionRequest{Key: strings.TrimSpace(in.Key)}); err != nil {
			return nil, changed{}, fmt.Errorf("the key was not taken: %w", err)
		}

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "subscription_delete",
		Description: "Remove the server's subscription key, so it may no longer use the enterprise repository, to move the key to another server, say. Without confirm it says what would go and removes nothing.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in certDeleteIn) (*mcp.CallToolResult, removal, error) {
		res, err := r.pbs.GetNodesByNodeSubscription(ctx, node)
		if err != nil {
			return nil, removal{}, fmt.Errorf("reading the subscription: %w", err)
		}
		if res.Answer == nil || res.Answer.Key == "" {
			return nil, removal{}, errors.New("the server has no subscription key to remove")
		}
		out := removal{}
		out.goes("the server's subscription key %s, %s, and with it the enterprise repository", res.Answer.Key, orNothing(res.Answer.Status, "of no known state"))
		if !in.Confirm {
			out.Note = "nothing was removed: call again with confirm to remove it"

			return nil, out, nil
		}
		if _, err := r.pbs.DeleteNodesByNodeSubscription(ctx, node); err != nil {
			return nil, removal{}, fmt.Errorf("the subscription key was not removed: %w", err)
		}
		out.done()

		return nil, out, nil
	})
}

// unknownless is a value the server says it does not know as nothing.
func unknownless(s string) string {
	if s == "unknown" {
		return ""
	}

	return s
}

// orEmpty is a list that is never nil, so it is answered as [] and not null.
func orEmpty[T any](list []T) []T {
	if list == nil {
		return []T{}
	}

	return list
}
