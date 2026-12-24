// Package pbstest is a canned Proxmox Backup Server for tests: it answers the API calls a test tells it to and records what it was asked. Every request
// it gets is also held against the definitions sdk/pbs is generated from - the call must be one the API has, and every value sent must be one that call
// takes - so a test that only meant to check an answer also proves the request was one the real server takes.
//
// It answers over HTTPS with a certificate of its own, as a real server does, so a client reaches it by its fingerprint.
//
// The live suites are what prove the canned answers match a real server.
package pbstest

import (
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/katbyte/go-kt/httpc"
	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/pandorest/config"
	"github.com/katbyte/pandorest/definitions"
	"github.com/katbyte/pbs-mcp/sdk/pandorest/workarounds"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
)

// Token is the API token the canned server takes, as a server shows one: its ID and its secret.
const Token = "test@pbs!unit:0d1e2a3b-4c5d-6e7f-8091-a2b3c4d5e6f7" //nolint:gosec // G101: a made-up token for a made-up server

// prefix is where the API sits under the server's address.
const prefix = "/api2/json"

// Request is one call the canned server was sent.
type Request struct {
	Method string
	// Path is the call's path as sent, without /api2/json: /admin/datastore/backups/snapshots
	Path  string
	Query url.Values
	// Body is what was sent with it, as it came
	Body string
}

// Sent is a JSON body as a record of its values, or nothing when there was none.
func (r Request) Sent() map[string]any {
	var sent map[string]any
	_ = json.Unmarshal([]byte(r.Body), &sent)

	return sent
}

// Server is a canned Proxmox Backup Server.
type Server struct {
	// URL is the address to give a client
	URL string

	tb          testing.TB
	defs        *definitions.Service
	fingerprint string
	certificate []byte

	mu      sync.Mutex
	answers map[string]answer
	then    map[string]func(Request)
	seen    []Request
}

// answer is what a call is answered with.
type answer struct {
	status int
	body   string
	// bare is an answer sent without a content type, as the server sends a refusal of the token
	bare bool
}

// loaded reads the definitions once for every canned server in a test binary.
var loaded = sync.OnceValues(func() (*definitions.Service, error) {
	_, here, _, ok := runtime.Caller(0)
	if !ok {
		return nil, errors.New("where this package is on disk could not be told")
	}

	svc, _ := config.Find(workarounds.Services, workarounds.Service)
	svc, err := svc.In(filepath.Join(filepath.Dir(here), "..", "..")).Resolve()
	if err != nil {
		return nil, err
	}

	return definitions.Load(svc.Path(svc.Definitions))
})

// New starts a canned server, closed when the test ends. It answers nothing until told to (Answer, Fail): a call with no answer fails the test.
func New(tb testing.TB) *Server {
	tb.Helper()

	defs, err := loaded()
	if err != nil {
		tb.Fatalf("reading the API definitions: %v", err)
	}
	s := &Server{tb: tb, defs: defs, answers: map[string]answer{}}
	srv := httptest.NewTLSServer(http.HandlerFunc(s.serve))
	tb.Cleanup(srv.Close)
	s.URL = srv.URL
	s.certificate = srv.Certificate().Raw

	sum := sha256.Sum256(s.certificate)
	hex := make([]string, len(sum))
	for i, b := range sum {
		hex[i] = fmt.Sprintf("%02X", b)
	}
	s.fingerprint = strings.Join(hex, ":")

	return s
}

// Fingerprint is the server's certificate's, as a real server's dashboard shows one.
func (s *Server) Fingerprint() string { return s.fingerprint }

// CertificatePEM is the server's certificate as a file holds one, for a client told to trust who signed it: it signed itself.
func (s *Server) CertificatePEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.certificate})
}

// Client is a client for the canned server, with its token, that trusts it by its fingerprint.
func (s *Server) Client() *pbs.Client {
	s.tb.Helper()

	trust, err := httpc.Certificate{Fingerprint: s.fingerprint}.TLS()
	if err != nil {
		s.tb.Fatal(err)
	}
	c, err := pbs.Connect(s.URL, Token, client.WithTLS(trust), client.WithRetry(httpc.Retry{Tries: 1}))
	if err != nil {
		s.tb.Fatal(err)
	}

	return c
}

// Answer makes a call - a method and a path without /api2/json, as sent: "GET /admin/datastore/backups/snapshots" - answer 200 with the JSON given,
// wrapped in {"data": ...} as the server wraps every answer.
func (s *Server) Answer(call, data string) {
	s.set(call, answer{status: http.StatusOK, body: `{"data":` + data + `}`})
}

// AnswerWhole is Answer with the whole body given, for an answer that sends more than data: a task's log sends its length beside it as total.
func (s *Server) AnswerWhole(call, body string) {
	s.set(call, answer{status: http.StatusOK, body: body})
}

// AnswerWhen is Answer for a call sent a value: a query parameter of a read, or a field of a write's body. A call that matches no such answer falls
// back to the call's own.
func (s *Server) AnswerWhen(call, param, value, data string) {
	s.set(call+"\x00"+param+"="+value, answer{status: http.StatusOK, body: `{"data":` + data + `}`})
}

// AnswerWholeWhen is AnswerWhen with the whole body given, as AnswerWhole is Answer: a page of a task's log, by where it starts.
func (s *Server) AnswerWholeWhen(call, param, value, body string) {
	s.set(call+"\x00"+param+"="+value, answer{status: http.StatusOK, body: body})
}

// Fail makes a call answer as the server does when it refuses one: the status, and its reason as text, though it says the text is JSON. A value it
// would not take is listed on a line of its own: "parameter verification failed:\n- 'store': value does not match the regex pattern".
func (s *Server) Fail(call string, status int, reason string) {
	s.set(call, answer{status: status, body: reason})
}

// Unauthorized makes every call answer as the server does to a token it does not take, whatever was set for it.
func (s *Server) Unauthorized() {
	s.set("*", answer{status: http.StatusUnauthorized, body: "authentication failed", bare: true})
}

func (s *Server) set(key string, a answer) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.answers[key] = a
}

// Then has the canned server do something when a call is made, before it answers: change what another call answers from then on, which is how a write
// comes to be read back.
func (s *Server) Then(call string, do func(Request)) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.then == nil {
		s.then = map[string]func(Request){}
	}
	s.then[call] = do
}

// Requests are the calls made of one kind, in order; "*" is every call, as it is for Answer.
func (s *Server) Requests(call string) []Request {
	s.mu.Lock()
	defer s.mu.Unlock()

	var out []Request
	for _, r := range s.seen {
		if call == "*" || r.Method+" "+r.Path == call {
			out = append(out, r)
		}
	}

	return out
}

// Last is the most recent call made of one kind; it fails the test when there was none.
func (s *Server) Last(call string) Request {
	s.tb.Helper()

	made := s.Requests(call)
	if len(made) == 0 {
		s.tb.Fatalf("%s was never called", call)
	}

	return made[len(made)-1]
}

// Calls is every call made, in order, as "METHOD /path".
func (s *Server) Calls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]string, 0, len(s.seen))
	for _, r := range s.seen {
		out = append(out, r.Method+" "+r.Path)
	}

	return out
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		s.tb.Errorf("%s %s: its body could not be read: %v", r.Method, r.URL.Path, err)
	}
	path, inAPI := strings.CutPrefix(r.URL.Path, prefix)
	if !inAPI {
		s.tb.Errorf("%s %s: the client called outside %s", r.Method, r.URL.Path, prefix)
	}
	req := Request{Method: r.Method, Path: path, Query: r.URL.Query(), Body: string(body)}
	call := req.Method + " " + req.Path
	s.check(r, req)

	s.mu.Lock()
	do := s.then[call]
	s.mu.Unlock()
	if do != nil {
		do(req)
	}

	s.mu.Lock()
	s.seen = append(s.seen, req)
	a, answered := s.answers[call]
	// an answer for what this call was sent comes before the call's own; when two values each have one, the first by name does, so a test gets the
	// same answer every run
	sent := map[string][]string{}
	maps(req.Query, sent)
	for name, value := range req.Sent() {
		sent[name] = append(sent[name], fmt.Sprint(value))
	}
	names := make([]string, 0, len(sent))
	for name := range sent {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range slices.Backward(names) {
		for _, value := range sent[name] {
			if given, ok := s.answers[call+"\x00"+name+"="+value]; ok {
				a, answered = given, true
			}
		}
	}
	if everything, ok := s.answers["*"]; ok {
		a, answered = everything, true
	}
	s.mu.Unlock()

	if !answered {
		s.tb.Errorf("the client called %s, which this test gave the canned server no answer for", call)
		http.NotFound(w, r)

		return
	}
	if !a.bare {
		w.Header().Set("Content-Type", "application/json;charset=UTF-8")
	}
	w.WriteHeader(a.status)
	_, _ = w.Write([]byte(a.body))
}

// maps adds a query's values to a record of values by name.
func maps(query url.Values, into map[string][]string) {
	for name, values := range query {
		into[name] = append(into[name], values...)
	}
}

// check holds a request against the API's definitions and the rules a client keeps.
func (s *Server) check(r *http.Request, req Request) {
	call := req.Method + " " + req.Path

	if got := r.Header.Get("Authorization"); got != "PBSAPIToken="+Token {
		s.tb.Errorf("%s: the token is sent as PBSAPIToken=<token> in Authorization, and it was %q", call, got)
	}
	if strings.Contains(r.URL.RawQuery, "0d1e2a3b") {
		s.tb.Errorf("%s: the token was sent in the address, which puts it in logs", call)
	}

	escaped, _ := strings.CutPrefix(r.URL.EscapedPath(), prefix)
	op := s.operation(req.Method, prefix+escaped)
	if op == nil {
		s.tb.Errorf("the client called %s, which the API definitions (Proxmox Backup Server %s) do not have", call, s.defs.APIVersion)

		return
	}

	takes := make([]string, 0, len(op.Options))
	for i := range op.Options {
		if op.Options[i].In == definitions.InQuery {
			takes = append(takes, op.Options[i].Name)
		}
	}
	for name := range req.Query {
		if !slices.Contains(takes, name) {
			s.tb.Errorf("%s was sent the query parameter %q, which the API definitions do not give it (it takes %s)", call, name, strings.Join(takes, ", "))
		}
	}

	if req.Body == "" {
		return
	}
	if op.Request == nil {
		s.tb.Errorf("%s was sent a body, which the API definitions do not give it", call)

		return
	}
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		s.tb.Errorf("%s was sent a body as %q, where the server takes JSON", call, ct)
	}
	model := s.defs.Models()[op.Request.Type.ReferenceName]
	if model == nil {
		return
	}
	fields := make([]string, 0, len(model.Fields))
	for _, f := range model.Fields {
		fields = append(fields, f.JSONName)
	}
	for name := range req.Sent() {
		if !slices.Contains(fields, name) {
			s.tb.Errorf("%s was sent %q, which the API definitions do not give it (it takes %s)", call, name, strings.Join(fields, ", "))
		}
	}
}

// operation is the API operation a method and a path as sent belong to: the one whose path matches segment for segment, a placeholder standing for
// any one segment, and the one with the fewest placeholders when several do.
func (s *Server) operation(method, path string) *definitions.Operation {
	sent := strings.Split(strings.Trim(path, "/"), "/")

	var (
		found *definitions.Operation
		fewer = -1
	)
	for _, op := range s.defs.Operations() {
		if op.Method != method {
			continue
		}
		template := strings.Split(strings.Trim(op.Path, "/"), "/")
		if len(template) != len(sent) {
			continue
		}

		placeholders, matches := 0, true
		for i, segment := range template {
			switch {
			case strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}"):
				placeholders++
			case segment != sent[i]:
				matches = false
			default:
			}
		}
		if matches && (fewer < 0 || placeholders < fewer) {
			found, fewer = op, placeholders
		}
	}

	return found
}
