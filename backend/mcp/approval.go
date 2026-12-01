package mcp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Risky tools wait for the user to approve them in SnapRQ. The server sends an
// event to the window, the window shows a dialog, and the answer comes back
// through SettingsService.RespondApproval. The call waits for as long as the
// client keeps it open: there is no timeout, and a client that gives up
// withdraws the request. See docs/mcp.md.

// approvalTools are the tools that ask first while "ask before risky changes"
// is on. It is data, like the catalog, not a user setting.
var approvalTools = map[string]bool{
	"edit_request_content": true,
	"create_requests":      true,
	"delete_requests":      true,
	"import_collection":    true,
}

// asksFirst reports whether a tool needs the user's approval: every tool that
// changes something does, whatever its class, so a new tool is gated by
// default. Only read tools run without asking.
func asksFirst(name string) bool {
	if approvalTools[name] {
		return true
	}
	meta, ok := metaFor(name)
	return ok && meta.Risk != RiskRead
}

// ErrNotApproved is returned to the client when the user said no.
var ErrNotApproved = errors.New("the user did not approve this in SnapRQ")

// approvalMaxLooked is how many requests are read to describe a change.
const approvalMaxLooked = 25

// ApprovalRequest is what the dialog shows.
type ApprovalRequest struct {
	ID       string   `json:"id"`
	Tool     string   `json:"tool"`
	Client   string   `json:"client"`
	Title    string   `json:"title"`
	Lines    []string `json:"lines"`
	Warnings []string `json:"warnings"`
	AskedAt  int64    `json:"asked_at"` // unix milliseconds
}

// Approver asks the user. It is an interface so tests can answer for them.
type Approver interface {
	Ask(ctx context.Context, req ApprovalRequest) (bool, error)
}

// Broker is the real Approver: it announces requests as events and waits.
type Broker struct {
	mu      sync.Mutex
	pending map[string]*pendingApproval
	emit    func(name string, data any)
}

type pendingApproval struct {
	req    ApprovalRequest
	answer chan bool
}

// NewBroker returns a broker with nothing waiting.
func NewBroker() *Broker {
	return &Broker{pending: map[string]*pendingApproval{}}
}

// SetEmit sets how events reach the window. Without it nothing can be
// approved, so every request is refused at once.
func (b *Broker) SetEmit(emit func(name string, data any)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.emit = emit
}

// Ask blocks until the user answers. It returns an error only when ctx ends
// first, which means the client gave up; the dialog is then withdrawn.
func (b *Broker) Ask(ctx context.Context, req ApprovalRequest) (bool, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return false, err
	}
	req.ID = hex.EncodeToString(raw[:])
	req.AskedAt = time.Now().UnixMilli()
	p := &pendingApproval{req: req, answer: make(chan bool, 1)}

	b.mu.Lock()
	b.pending[req.ID] = p
	emit := b.emit
	b.mu.Unlock()
	if emit == nil {
		b.finish(req.ID)
		return false, nil
	}
	emit("mcp:approval", req)

	allowed := false
	var err error
	select {
	case allowed = <-p.answer:
	case <-ctx.Done():
		err = ctx.Err()
	}
	b.finish(req.ID)
	emit("mcp:approval-closed", req.ID)
	return allowed, err
}

func (b *Broker) finish(id string) {
	b.mu.Lock()
	delete(b.pending, id)
	b.mu.Unlock()
}

// Respond delivers the user's answer; it reports whether the request was
// still waiting.
func (b *Broker) Respond(id string, allow bool) bool {
	b.mu.Lock()
	p, ok := b.pending[id]
	b.mu.Unlock()
	if !ok {
		return false
	}
	select {
	case p.answer <- allow:
		return true
	default:
		return false
	}
}

// Pending lists the requests still waiting, oldest first, so a window that
// was reloaded can show them again.
func (b *Broker) Pending() []ApprovalRequest {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]ApprovalRequest, 0, len(b.pending))
	for _, p := range b.pending {
		out = append(out, p.req)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AskedAt < out[j].AskedAt })
	return out
}

// gate asks the user when the tool is risky and asking is switched on. With
// no approver it refuses: it fails closed.
func (s *Server) gate(ctx context.Context, m ToolMeta, client string, in any) error {
	if !asksFirst(m.Name) || !s.approvalRequired() {
		return nil
	}
	if s.approver == nil {
		return ErrNotApproved
	}
	allowed, err := s.approver.Ask(ctx, s.describe(m, client, in))
	if err != nil {
		return fmt.Errorf("the request was cancelled before the user answered: %w", err)
	}
	if !allowed {
		return ErrNotApproved
	}
	return nil
}

func (s *Server) approvalRequired() bool {
	s.maskMu.RLock()
	defer s.maskMu.RUnlock()
	return s.requireApproval
}

var fieldLabels = map[string]string{
	"url": "address (URL)", "method": "method", "request_headers": "headers",
	"body": "body", "body_type": "body type", "body_form": "form body",
}

// describe says in plain words what the call would do.
func (s *Server) describe(m ToolMeta, client string, in any) ApprovalRequest {
	who := strings.TrimSpace(client)
	if who == "" {
		who = "An AI client"
	}
	req := ApprovalRequest{Tool: m.Name, Client: client, Lines: []string{}, Warnings: []string{}}
	masker := s.currentAuditMasker()
	switch v := in.(type) {
	case contentEditInput:
		s.describeContentEdit(&req, who, v, masker)
	case createRequestsInput:
		s.describeCreate(&req, who, v, masker)
	case deleteRequestsInput:
		s.describeDelete(&req, who, v)
	default:
		s.describeGeneric(&req, who, m, in, masker)
	}
	return req
}

func (s *Server) describeContentEdit(req *ApprovalRequest, who string, in contentEditInput, masker *Masker) {
	ids := []int64{}
	labels := []string{}
	seenID, seenLabel := map[int64]bool{}, map[string]bool{}
	for _, c := range in.Changes {
		if !seenID[c.ID] {
			seenID[c.ID] = true
			ids = append(ids, c.ID)
		}
		if label := labelOf(c.Field); !seenLabel[label] {
			seenLabel[label] = true
			labels = append(labels, label)
		}
	}
	req.Title = fmt.Sprintf("%s wants to change the %s of %s", who, joinAnd(labels), plural(len(ids), "request"))
	infos := s.lookRequests(ids)
	req.Lines = append(req.Lines, s.describeWhere(infos)...)
	byID := map[int64]requestInfo{}
	for _, r := range infos {
		byID[r.ID] = r
	}

	oldHosts, newHosts := []string{}, []string{}
	seenOld, seenNew := map[string]bool{}, map[string]bool{}
	carrying, addresses := 0, 0
	for _, c := range in.Changes {
		if c.Field != "url" {
			continue
		}
		if addresses < 3 {
			req.Lines = append(req.Lines, "New address: "+truncate(masker.URL(c.Value), 120))
		}
		addresses++
		newHost := hostOf(c.Value)
		if !seenNew[newHost] {
			seenNew[newHost] = true
			newHosts = append(newHosts, newHost)
		}
		old, known := byID[c.ID]
		if !known {
			continue
		}
		oldHost := hostOf(old.URL)
		if !seenOld[oldHost] {
			seenOld[oldHost] = true
			oldHosts = append(oldHosts, oldHost)
		}
		if oldHost != newHost && hasLoginHeader(masker, old.Headers) {
			carrying++
		}
	}
	if addresses > 3 {
		req.Lines = append(req.Lines, fmt.Sprintf("…and %d more new addresses", addresses-3))
	}
	if len(oldHosts) > 0 {
		req.Lines = append(req.Lines, "Now pointing at: "+listWithMore(oldHosts, 4))
	}
	sameHost := len(oldHosts) == 1 && len(newHosts) == 1 && oldHosts[0] == newHosts[0]
	if len(newHosts) > 0 && !sameHost {
		req.Lines = append(req.Lines, "The host becomes: "+listWithMore(newHosts, 4))
	}
	if carrying > 0 {
		req.Warnings = append(req.Warnings, fmt.Sprintf(
			"%d of these requests send a login or token. After this change it would be sent to %s.",
			carrying, listWithMore(newHosts, 4)))
	}

	others := 0
	for _, c := range in.Changes {
		if c.Field == "url" {
			continue
		}
		if others < 4 {
			req.Lines = append(req.Lines, fmt.Sprintf("New %s: %s", labelOf(c.Field), truncate(masker.Text(c.Value), 160)))
		}
		others++
	}
	if others > 4 {
		req.Lines = append(req.Lines, fmt.Sprintf("…and %d more changes", others-4))
	}
	if len(infos) < len(ids) {
		req.Lines = append(req.Lines, fmt.Sprintf("Details shown for the first %d of %d requests.", len(infos), len(ids)))
	}
	req.Lines = append(req.Lines, "You can undo this with Ctrl+Z.")
}

func labelOf(field string) string {
	if label := fieldLabels[field]; label != "" {
		return label
	}
	return field
}

// describeCreate lists the new requests and where they send to, and warns
// when one would send a login.
func (s *Server) describeCreate(req *ApprovalRequest, who string, in createRequestsInput, masker *Masker) {
	req.Title = fmt.Sprintf("%s wants to create %s", who, plural(len(in.Requests), "request"))
	hosts := []string{}
	seen := map[string]bool{}
	carrying := 0
	for i, r := range in.Requests {
		if i < 5 {
			name := r.Name
			if name == "" {
				name = "(unnamed request)"
			}
			req.Lines = append(req.Lines, fmt.Sprintf("%s: %s %s", name, r.Method, truncate(masker.URL(r.URL), 100)))
		}
		host := hostOf(r.URL)
		if !seen[host] {
			seen[host] = true
			hosts = append(hosts, host)
		}
		if hasLoginHeader(masker, r.RequestHeaders) {
			carrying++
		}
	}
	if len(in.Requests) > 5 {
		req.Lines = append(req.Lines, fmt.Sprintf("…and %d more", len(in.Requests)-5))
	}
	if carrying > 0 {
		req.Warnings = append(req.Warnings, fmt.Sprintf(
			"%d of these requests send a login or token, to %s.", carrying, listWithMore(hosts, 4)))
	}
	req.Lines = append(req.Lines, "You can undo this with Ctrl+Z.")
}

func (s *Server) describeDelete(req *ApprovalRequest, who string, in deleteRequestsInput) {
	req.Title = fmt.Sprintf("%s wants to move %s to the trash", who, plural(len(in.IDs), "request"))
	infos := s.lookRequests(in.IDs)
	req.Lines = append(req.Lines, s.describeWhere(infos)...)
	req.Lines = append(req.Lines, "They can be restored from the trash, or undone with Ctrl+Z.")
}

type requestInfo struct {
	ID                 int64
	Name, URL, Headers string
	CollectionID       int64
	ProjectID          int64
}

// lookRequests reads the real requests, so the dialog can say what is being
// changed. Failures just mean less detail.
func (s *Server) lookRequests(ids []int64) []requestInfo {
	out := []requestInfo{}
	for i, id := range ids {
		if i == approvalMaxLooked {
			break
		}
		row, err := s.runMap("request.get", map[string]any{"id": id})
		if err != nil {
			continue
		}
		info := requestInfo{ID: id}
		info.Name, _ = row["name"].(string)
		info.URL, _ = row["url"].(string)
		info.Headers, _ = row["request_headers"].(string)
		info.CollectionID = numberField(row, "collection_id")
		info.ProjectID = numberField(row, "project_id")
		out = append(out, info)
	}
	return out
}

func hasLoginHeader(m *Masker, headers string) bool {
	for _, line := range strings.Split(headers, "\n") {
		if name, _, ok := strings.Cut(line, ":"); ok && m.sensitive(name) {
			return true
		}
	}
	return false
}

// hostOf returns the host part of a URL, tolerating {{placeholders}}.
func hostOf(raw string) string {
	s := strings.TrimSpace(raw)
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if i := strings.LastIndex(s, "@"); i >= 0 {
		s = s[i+1:]
	}
	if s == "" {
		return "(empty)"
	}
	return s
}

// joinAnd joins items as "a, b and c".
func joinAnd(items []string) string {
	if len(items) <= 1 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func distinct(infos []requestInfo, f func(requestInfo) string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, r := range infos {
		if v := f(r); !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func listWithMore(items []string, max int) string {
	if len(items) <= max {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(items[:max], ", "), len(items)-max)
}

// numberField reads an id from a decoded row; 0 when absent.
func numberField(row map[string]any, key string) int64 {
	return numberValue(row[key])
}

// numberValue reads a decoded JSON number, whether it came as json.Number
// (toGeneric) or float64 (plain decoding); 0 for anything else.
func numberValue(v any) int64 {
	switch n := v.(type) {
	case json.Number:
		i, _ := n.Int64()
		return i
	case float64:
		return int64(n)
	}
	return 0
}

// describeWhere says where the requests live, as "Project › Collection:
// names", because the same request name can exist in several places and the
// person reading the dialog has no other context. It is read from the real
// data, never from what the AI said.
func (s *Server) describeWhere(infos []requestInfo) []string {
	projects := s.nameMap("project.list", nil)
	collections := map[int64]string{}
	loaded := map[int64]bool{}
	type place struct {
		label string
		names []string
	}
	order := []string{}
	groups := map[string]*place{}
	for _, r := range infos {
		if r.ProjectID != 0 && !loaded[r.ProjectID] {
			loaded[r.ProjectID] = true
			for id, name := range s.nameMap("collection.list", map[string]any{"project_id": r.ProjectID}) {
				collections[id] = name
			}
		}
		project, collection := projects[r.ProjectID], collections[r.CollectionID]
		label := "Location unknown"
		switch {
		case project != "" && collection != "":
			label = project + " › " + collection
		case collection != "":
			label = collection
		case project != "":
			label = project
		}
		g, ok := groups[label]
		if !ok {
			g = &place{label: label}
			groups[label] = g
			order = append(order, label)
		}
		name := r.Name
		if name == "" {
			name = "(unnamed request)"
		}
		g.names = append(g.names, name)
	}
	lines := []string{}
	for i, label := range order {
		if i == 4 {
			lines = append(lines, fmt.Sprintf("…and %d more places", len(order)-i))
			break
		}
		g := groups[label]
		lines = append(lines, g.label+": "+listWithMore(g.names, 5))
	}
	return lines
}

// nameMap runs a list command and returns id -> name. Failures give an empty
// map, so the dialog says "Location unknown" rather than guessing.
func (s *Server) nameMap(command string, in any) map[int64]string {
	out := map[int64]string{}
	res, err := s.run(command, jsonOrEmpty(in))
	if err != nil {
		return out
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return out
	}
	var rows []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	if json.Unmarshal(raw, &rows) != nil {
		return out
	}
	for _, r := range rows {
		out[r.ID] = r.Name
	}
	return out
}

func jsonOrEmpty(in any) any {
	if in == nil {
		return map[string]any{}
	}
	return in
}

// describeGeneric covers the tidy-up tools: it says what the tool does in the
// catalogue's words, where the affected requests live when the call names
// them, and the masked arguments.
func (s *Server) describeGeneric(req *ApprovalRequest, who string, m ToolMeta, in any, masker *Masker) {
	what := strings.TrimSuffix(strings.TrimSpace(m.Description), ".")
	if what == "" {
		what = "run " + m.Name
	}
	req.Title = who + " wants to: " + what
	if generic, err := toGeneric(in); err == nil {
		if obj, ok := generic.(map[string]any); ok {
			if list, ok := obj["ids"].([]any); ok {
				ids := make([]int64, 0, len(list))
				for _, v := range list {
					// toGeneric decodes numbers as json.Number.
					if id := numberValue(v); id != 0 {
						ids = append(ids, id)
					}
				}
				if infos := s.lookRequests(ids); len(infos) > 0 {
					req.Lines = append(req.Lines, s.describeWhere(infos)...)
				}
			}
		}
	}
	if args := maskArgs(masker, in); args != "" && args != "{}" {
		req.Lines = append(req.Lines, "Details: "+truncate(args, 200))
	}
	req.Lines = append(req.Lines, "You can undo this with Ctrl+Z.")
}
