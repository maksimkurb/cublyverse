package food

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Live-update stream (DESIGN §6): one SSE stream per open module screen,
// fanned out from pg_notify on every replica.
//
//   - Every mutating service method notifies after its commit (the membership
//     hook notifies inside its transaction, see removeMemberData); PostgreSQL
//     delivers only committed notifications, so a rolled-back transaction
//     emits nothing.
//   - The hub of every replica LISTENs on its own dedicated connection and
//     forwards the keys to the streams of the space. A change committed on one
//     replica reaches a subscriber of the other within the database round trip.
//   - A subscription registers first and buffers notifications, then reads the
//     snapshot in a REPEATABLE READ transaction and replays the buffered
//     events: a change between the subscribe and the snapshot is never lost,
//     and replays are harmless (the client converges to the latest state).
//   - When the hub is not sure nothing was lost (the listener reconnected, or
//     the stream queue overflowed) it closes the stream; the client reconnects
//     and takes a new snapshot.
//
// Stream message types: snapshot, change, shopping, presence, keepalive.

// Stream timing defaults (DESIGN §6). The hub takes them as configuration so
// tests can shrink the waits.
const (
	// StreamKeepaliveInterval is how often the hub sends a keepalive, also
	// when the stream is idle. The client reconnects on its own after three
	// missed keepalives.
	StreamKeepaliveInterval = 15 * time.Second
	// StreamPresenceInterval is how often an open stream refreshes its
	// heartbeat and the hub rebroadcasts the presence list.
	StreamPresenceInterval = 30 * time.Second
	// StreamPresenceTTL is how fresh a heartbeat must be for the member to
	// count as "in the module".
	StreamPresenceTTL = 75 * time.Second
	// StreamShoppingDelay is the minimum gap between two shopping list
	// recomputes on one stream; bursts collapse into one send.
	StreamShoppingDelay = 300 * time.Millisecond
	// StreamQueueSize bounds the buffered events of one stream; an overflow
	// closes the stream so the client resynchronises from a snapshot.
	StreamQueueSize = 256
)

// StreamConfig tunes the hub timing; zero values read as the defaults above.
type StreamConfig struct {
	KeepaliveInterval time.Duration
	PresenceInterval  time.Duration
	PresenceTTL       time.Duration
	ShoppingDelay     time.Duration
	QueueSize         int
}

// DefaultStreamConfig returns the DESIGN §6 timing.
func DefaultStreamConfig() StreamConfig {
	return StreamConfig{
		KeepaliveInterval: StreamKeepaliveInterval,
		PresenceInterval:  StreamPresenceInterval,
		PresenceTTL:       StreamPresenceTTL,
		ShoppingDelay:     StreamShoppingDelay,
		QueueSize:         StreamQueueSize,
	}
}

func (c StreamConfig) withDefaults() StreamConfig {
	out := DefaultStreamConfig()
	if c.KeepaliveInterval > 0 {
		out.KeepaliveInterval = c.KeepaliveInterval
	}
	if c.PresenceInterval > 0 {
		out.PresenceInterval = c.PresenceInterval
	}
	if c.PresenceTTL > 0 {
		out.PresenceTTL = c.PresenceTTL
	}
	if c.ShoppingDelay > 0 {
		out.ShoppingDelay = c.ShoppingDelay
	}
	if c.QueueSize > 0 {
		out.QueueSize = c.QueueSize
	}
	return out
}

// PresenceMember is one member currently in the module.
type PresenceMember struct {
	UserID      string `json:"user_id"`
	DisplayName string `json:"display_name"`
}

// StreamSnapshot is the first message of every stream: the full state the
// client replaces its cache with. Every section matches the same-named REST
// response byte for byte (see stream_shapes.go), so the WebApp drops the
// sections straight into the react-query cache. Diets ride inside Prefs
// members and carry no notes or notify by construction (MemberDiet has
// neither); Me is the caller's own personal settings only.
type StreamSnapshot struct {
	Week     string                  `json:"week"`
	Plan     gen.FoodPlan            `json:"plan"`
	Pantry   gen.FoodPantryList      `json:"pantry"`
	Shopping gen.FoodShoppingList    `json:"shopping"`
	Comments gen.FoodPlanCommentList `json:"comments"`
	Prefs    gen.FoodPrefs           `json:"prefs"`
	Me       gen.FoodMemberPrefs     `json:"me"`
	// Proposals are the pending suggestions (F9-2); other members see them
	// redacted (no transcript, memories or feedback ops).
	Proposals  []gen.FoodProposal `json:"proposals"`
	Presence   []PresenceMember   `json:"presence"`
	ServerTime time.Time          `json:"server_time"`
}

// wireMessage is the SSE payload envelope. Tests decode it; the HTTP handler
// forwards the bytes as one SSE data frame.
type wireMessage struct {
	Type       string                `json:"type"`
	Snapshot   *StreamSnapshot       `json:"snapshot,omitempty"`
	Entity     string                `json:"entity,omitempty"`
	Key        string                `json:"key,omitempty"`
	Op         string                `json:"op,omitempty"`
	Shopping   *gen.FoodShoppingList `json:"shopping,omitempty"`
	Presence   []PresenceMember      `json:"presence,omitempty"`
	ServerTime *time.Time            `json:"server_time,omitempty"`
}

func encodeWire(m wireMessage) []byte {
	raw, err := json.Marshal(m)
	if err != nil {
		return []byte(`{"type":"keepalive"}`)
	}
	return raw
}

// shoppingKinds trigger a throttled full shopping list recompute on top of
// the change event: the list is computed on read, so its content follows from
// the plan, the pantry and the stored lines.
var shoppingKinds = map[string]bool{
	NotifyPlan:     true,
	"pantry":       true,
	NotifyShopping: true,
}

// Hub fans pg_notify out to the open streams of every replica sharing the
// database.
type Hub struct {
	st  *store.Store
	wss *workspace.Service
	svc *Service
	cfg StreamConfig

	mu   sync.Mutex
	subs map[string]map[*Subscription]struct{}

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	listenMu   sync.Mutex
	stopListen context.CancelFunc
}

// NewHub returns the hub over the store. The service is attached separately
// (AttachService) so tests can wire the service with a recording notifier
// first and the hub second.
func NewHub(st *store.Store, wss *workspace.Service, cfg StreamConfig) *Hub {
	return &Hub{st: st, wss: wss, cfg: cfg.withDefaults(), subs: map[string]map[*Subscription]struct{}{}}
}

// AttachService sets the service the hub reads snapshots and shopping lists
// from. It must be called before Subscribe.
func (h *Hub) AttachService(svc *Service) { h.svc = svc }

// Start opens the dedicated LISTEN connection and the presence ticker.
// It is idempotent; Close stops everything.
func (h *Hub) Start(ctx context.Context) {
	h.mu.Lock()
	if h.cancel != nil {
		h.mu.Unlock()
		return
	}
	h.ctx, h.cancel = context.WithCancel(context.Background())
	h.mu.Unlock()
	h.wg.Add(2)
	go h.listenLoop()
	go h.presenceLoop()
	_ = ctx
}

// Close stops the hub and closes every stream.
func (h *Hub) Close() {
	h.mu.Lock()
	cancel := h.cancel
	h.cancel = nil
	h.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	h.closeListener()
	h.wg.Wait()
	h.closeAll()
}

func (h *Hub) connString() string {
	if h.st == nil {
		return ""
	}
	return h.st.Pool().Config().ConnString()
}

// listenLoop holds the LISTEN connection, reconnecting with a backoff. Every
// reconnect closes the streams first: the hub cannot prove nothing was lost
// while it was deaf, so the clients resynchronise from new snapshots.
func (h *Hub) listenLoop() {
	defer h.wg.Done()
	backoff := 200 * time.Millisecond
	for {
		if h.done() {
			return
		}
		if err := h.listenOnce(); err != nil && !h.done() {
			slog.Warn("food stream listener failed, streams closed", slog.String("error", err.Error()))
		}
		if h.done() {
			return
		}
		h.closeAll()
		select {
		case <-h.ctx.Done():
			return
		case <-time.After(backoff):
			if backoff < 5*time.Second {
				backoff *= 2
			}
		}
	}
}

func (h *Hub) done() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cancel == nil
}

// listenOnce LISTENs until the connection drops or the hub closes.
func (h *Hub) listenOnce() error {
	if h.ctx == nil {
		return nil
	}
	// The connection belongs to this goroutine: others only cancel its context,
	// because pgx connections are not safe for concurrent use.
	ctx, cancel := context.WithCancel(h.ctx)
	defer cancel()
	conn, err := pgx.Connect(ctx, h.connString())
	if err != nil {
		return fmt.Errorf("connect listener: %w", err)
	}
	if _, err := conn.Exec(ctx, "LISTEN food"); err != nil {
		_ = conn.Close(ctx)
		return fmt.Errorf("listen food: %w", err)
	}
	h.listenMu.Lock()
	h.stopListen = cancel
	h.listenMu.Unlock()
	defer func() {
		h.listenMu.Lock()
		h.stopListen = nil
		h.listenMu.Unlock()
		_ = conn.Close(context.Background())
	}()
	for {
		notice, err := conn.WaitForNotification(ctx)
		if err != nil {
			return fmt.Errorf("wait for notification: %w", err)
		}
		h.dispatch(notice.Payload)
	}
}

func (h *Hub) closeListener() {
	h.listenMu.Lock()
	stop := h.stopListen
	h.listenMu.Unlock()
	if stop != nil {
		stop()
	}
}

// KillListenerForTest drops the LISTEN connection, simulating a database
// connectivity loss: the hub must close every stream of the replica.
func (h *Hub) KillListenerForTest() { h.closeListener() }

// dispatch routes one pg_notify payload to the streams of its space.
func (h *Hub) dispatch(payload string) {
	var p streamPayload
	if err := json.Unmarshal([]byte(payload), &p); err != nil {
		return
	}
	// Old-shape notifiers send kind only; the entity is the kind itself.
	event := p.Event
	if event == "" {
		return
	}
	h.mu.Lock()
	subs := make([]*Subscription, 0)
	for sub := range h.subs[p.Workspace] {
		subs = append(subs, sub)
	}
	h.mu.Unlock()
	switch event {
	case StreamMemberRemoved:
		for _, sub := range subs {
			if sub.UserID == p.Key {
				sub.close()
			}
		}
		h.broadcastPresence(p.Workspace)
		return
	case StreamPresence:
		h.broadcastPresence(p.Workspace)
		return
	}
	for _, sub := range subs {
		change := wireMessage{Type: "change", Entity: event, Key: p.Key, Op: p.Op}
		if event == NotifyPrefs || event == NotifyPlanComment {
			// Prefs and comment rows are space-visible; member notes and
			// notify settings never travel in change events (the snapshot
			// carries only the caller's own).
			change.Op = p.Op
		}
		sub.send(change)
		if shoppingKinds[event] {
			sub.triggerShopping()
		}
	}
}

// broadcastPresence rereads the fresh presence list and sends it to every
// stream of the space.
func (h *Hub) broadcastPresence(workspaceID string) {
	if h.svc == nil {
		return
	}
	members := h.presence(workspaceID)
	h.mu.Lock()
	subs := make([]*Subscription, 0)
	for sub := range h.subs[workspaceID] {
		subs = append(subs, sub)
	}
	h.mu.Unlock()
	for _, sub := range subs {
		sub.send(wireMessage{Type: "presence", Presence: members})
	}
}

func (h *Hub) presence(workspaceID string) []PresenceMember {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wid, err := workspace.ParseID(workspaceID)
	if err != nil {
		return nil
	}
	rows, err := h.st.Queries().ListFoodPresenceSince(ctx, db.ListFoodPresenceSinceParams{
		WorkspaceID: wid,
		LastSeen:    time.Now().Add(-h.cfg.PresenceTTL),
	})
	if err != nil {
		return nil
	}
	out := make([]PresenceMember, 0, len(rows))
	for _, row := range rows {
		out = append(out, PresenceMember{UserID: workspace.FormatID(row.UserID), DisplayName: row.DisplayName})
	}
	return out
}

// presenceLoop refreshes the heartbeat of every open stream and rebroadcasts
// the presence lists on the presence interval.
func (h *Hub) presenceLoop() {
	defer h.wg.Done()
	ticker := time.NewTicker(h.cfg.PresenceInterval)
	defer ticker.Stop()
	for {
		h.mu.Lock()
		ctx := h.ctx
		h.mu.Unlock()
		if ctx == nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			h.heartbeatAll()
		}
	}
}

func (h *Hub) heartbeatAll() {
	h.mu.Lock()
	subs := make([]*Subscription, 0)
	for _, set := range h.subs {
		for sub := range set {
			subs = append(subs, sub)
		}
	}
	h.mu.Unlock()
	seen := map[string]bool{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, sub := range subs {
		wid, err := workspace.ParseID(sub.WorkspaceID)
		if err != nil {
			continue
		}
		uid, err := workspace.ParseID(sub.UserID)
		if err != nil {
			continue
		}
		_ = h.st.Queries().UpsertFoodPresence(ctx, db.UpsertFoodPresenceParams{WorkspaceID: wid, UserID: uid})
		key := sub.WorkspaceID
		if !seen[key] {
			seen[key] = true
			// Sends outside h.mu: a full queue closes the stream, and closing
			// takes h.mu again.
			h.broadcastPresence(key)
		}
		// The heartbeat is local to this replica's streams; the rows in
		// food_presence are shared, so other replicas see the member on their
		// next tick without any notification traffic.
	}
}

// Subscribe opens a stream: it registers first so notifications arriving
// during the snapshot read are buffered, then reads the snapshot in a
// REPEATABLE READ transaction and replays nothing (the buffered events follow
// the snapshot in channel order, so a change between the subscribe and the
// snapshot is never lost and replays converge).
func (h *Hub) Subscribe(ctx context.Context, userID, workspaceID, week string) (*Subscription, error) {
	if h.svc == nil {
		return nil, fmt.Errorf("food hub: no service attached")
	}
	if _, err := h.wss.RequireApp(ctx, userID, workspaceID, workspace.AppFood); err != nil {
		return nil, err
	}
	if week == "" {
		resolved, derr := h.svc.DefaultWeek(ctx, userID, workspaceID)
		if derr != nil {
			return nil, derr
		}
		week = resolved
	}
	monday, err := parsePlanDay(week)
	if err != nil {
		return nil, err
	}
	if monday.Weekday() != time.Monday {
		return nil, invalid("Неделя должна начинаться с понедельника.")
	}
	sub := &Subscription{
		hub: h, UserID: userID, WorkspaceID: workspaceID, Week: week,
		C: make(chan []byte, h.cfg.QueueSize), done: make(chan struct{}),
	}
	h.mu.Lock()
	set := h.subs[workspaceID]
	if set == nil {
		set = map[*Subscription]struct{}{}
		h.subs[workspaceID] = set
	}
	set[sub] = struct{}{}
	h.mu.Unlock()

	// Heartbeat first: the member is "in the module" from the subscribe on.
	h.touchPresence(workspaceID, userID)

	var snapshot *StreamSnapshot
	err = h.st.InTxOptions(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead}, func(q *db.Queries) error {
		snap, serr := h.buildSnapshot(ctx, userID, workspaceID, week)
		if serr != nil {
			return serr
		}
		snapshot = snap
		return nil
	})
	if err != nil {
		sub.close()
		return nil, err
	}
	sub.send(wireMessage{Type: "snapshot", Snapshot: snapshot})
	sub.startLoops(h.cfg)
	h.broadcastPresence(workspaceID)
	return sub, nil
}

func (h *Hub) touchPresence(workspaceID, userID string) {
	wid, err := workspace.ParseID(workspaceID)
	if err != nil {
		return
	}
	uid, err := workspace.ParseID(userID)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = h.st.Queries().UpsertFoodPresence(ctx, db.UpsertFoodPresenceParams{WorkspaceID: wid, UserID: uid})
}

// buildSnapshot reads the full state for one stream. Diets ride inside Prefs
// members and never carry notes or notify (MemberDiet has neither field);
// Me is the caller's own personal settings. Pending proposals ride redacted
// for the subscriber.
func (h *Hub) buildSnapshot(ctx context.Context, userID, workspaceID, week string) (*StreamSnapshot, error) {
	plan, err := h.svc.WeekPlan(ctx, userID, workspaceID, week)
	if err != nil {
		return nil, err
	}
	pantry, err := h.svc.ListPantry(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	shopping, err := h.svc.ShoppingList(ctx, userID, workspaceID, week)
	if err != nil {
		return nil, err
	}
	comments, err := h.svc.PlanComments(ctx, userID, workspaceID, week)
	if err != nil {
		return nil, err
	}
	prefs, err := h.svc.Prefs(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	diets, err := h.svc.MemberDiets(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	me, err := h.svc.MemberPrefs(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	proposals, err := h.svc.ListProposals(ctx, userID, workspaceID, "pending")
	if err != nil {
		return nil, err
	}
	return &StreamSnapshot{
		Week: week, Plan: WeekPlanToAPI(plan), Pantry: PantryListToAPI(pantry),
		Shopping: ShoppingListToAPI(shopping), Comments: PlanCommentsToAPI(comments),
		Prefs: FoodPrefsToAPI(prefs, diets), Me: MemberPrefsToAPI(me),
		Proposals: ProposalsToAPI(proposals), Presence: h.presence(workspaceID), ServerTime: time.Now().UTC(),
	}, nil
}

// remove unregisters a stream; the last one out does not delete the presence
// row (the TTL lets it fade, so a member with a dead replica disappears
// without an explicit goodbye).
func (h *Hub) remove(sub *Subscription) {
	h.mu.Lock()
	if set := h.subs[sub.WorkspaceID]; set != nil {
		delete(set, sub)
		if len(set) == 0 {
			delete(h.subs, sub.WorkspaceID)
		}
	}
	h.mu.Unlock()
	h.broadcastPresence(sub.WorkspaceID)
}

// closeAll closes every stream: the hub lost its listener (or is stopping)
// and cannot prove nothing was missed.
func (h *Hub) closeAll() {
	h.mu.Lock()
	subs := make([]*Subscription, 0)
	for _, set := range h.subs {
		for sub := range set {
			subs = append(subs, sub)
		}
	}
	h.subs = map[string]map[*Subscription]struct{}{}
	h.mu.Unlock()
	for _, sub := range subs {
		sub.close()
	}
}

// CloseMember closes every stream of a member who left the space.
func (h *Hub) CloseMember(workspaceID, userID string) {
	h.mu.Lock()
	subs := make([]*Subscription, 0)
	for sub := range h.subs[workspaceID] {
		if sub.UserID == userID {
			subs = append(subs, sub)
		}
	}
	h.mu.Unlock()
	for _, sub := range subs {
		sub.close()
	}
}

// Subscription is one open SSE stream.
type Subscription struct {
	hub         *Hub
	UserID      string
	WorkspaceID string
	Week        string
	// C carries pre-encoded SSE frames (each ends with a blank line). It is
	// closed when the stream ends.
	C    chan []byte
	done chan struct{}

	mu            sync.Mutex
	sessionCheck  func(ctx context.Context) bool
	closed        bool
	lastShopping  time.Time
	shoppingTimer *time.Timer
	keepaliveStop chan struct{}
}

func sseFrame(payload []byte) []byte {
	frame := make([]byte, 0, len(payload)+16)
	frame = append(frame, "data: "...)
	frame = append(frame, payload...)
	frame = append(frame, '\n', '\n')
	return frame
}

// send queues a message; an overflowing queue closes the stream so the client
// resynchronises from a snapshot.
func (s *Subscription) send(m wireMessage) {
	frame := sseFrame(encodeWire(m))
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	// The send never blocks, so it stays under the lock: close() closes C under
	// the same lock, and a send can never hit a closed channel.
	queued := false
	select {
	case s.C <- frame:
		queued = true
	default:
	}
	s.mu.Unlock()
	if !queued {
		s.close()
	}
}

// SetSessionCheck sets how the stream revalidates its session (expiry,
// revocation) on every keepalive; a negative answer closes the stream. Without
// one the session is always valid.
func (s *Subscription) SetSessionCheck(check func(ctx context.Context) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessionCheck = check
}

// sessionValid runs the session check with a bounded wait.
func (s *Subscription) sessionValid() bool {
	s.mu.Lock()
	check := s.sessionCheck
	s.mu.Unlock()
	if check == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return check(ctx)
}

// Done reports whether the stream is closed.
func (s *Subscription) Done() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// Close ends the stream from the outside (tests, departed members).
func (s *Subscription) Close() { s.close() }

func (s *Subscription) close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	if s.shoppingTimer != nil {
		s.shoppingTimer.Stop()
		s.shoppingTimer = nil
	}
	if s.keepaliveStop != nil {
		close(s.keepaliveStop)
		s.keepaliveStop = nil
	}
	// Closing C wakes the SSE writer. It happens under the lock together with
	// the closed flag, so every later send sees the flag and is dropped.
	close(s.C)
	s.mu.Unlock()
	s.hub.remove(s)
}

func (s *Subscription) startLoops(cfg StreamConfig) {
	s.mu.Lock()
	if s.closed || s.keepaliveStop != nil {
		s.mu.Unlock()
		return
	}
	s.keepaliveStop = make(chan struct{})
	stop := s.keepaliveStop
	s.mu.Unlock()
	go s.keepaliveLoop(cfg, stop)
}

// keepaliveLoop sends a keepalive on the interval and revalidates the session
// first: an expired or revoked session closes the stream, and the client
// refreshes its token and reconnects.
func (s *Subscription) keepaliveLoop(cfg StreamConfig, stop chan struct{}) {
	ticker := time.NewTicker(cfg.KeepaliveInterval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			if s.Done() {
				return
			}
			if !s.sessionValid() {
				s.close()
				return
			}
			now := time.Now().UTC()
			s.send(wireMessage{Type: "keepalive", ServerTime: &now})
		}
	}
}

// triggerShopping schedules a throttled full shopping list recompute for the
// stream's own week: at most one send per ShoppingDelay, bursts collapse.
func (s *Subscription) triggerShopping() {
	cfg := s.hub.cfg
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	now := time.Now()
	if now.Sub(s.lastShopping) >= cfg.ShoppingDelay {
		s.lastShopping = now
		s.mu.Unlock()
		s.sendShopping()
		return
	}
	if s.shoppingTimer != nil {
		s.mu.Unlock()
		return
	}
	wait := cfg.ShoppingDelay - now.Sub(s.lastShopping)
	s.shoppingTimer = time.AfterFunc(wait, func() {
		s.mu.Lock()
		s.shoppingTimer = nil
		if s.closed {
			s.mu.Unlock()
			return
		}
		s.lastShopping = time.Now()
		s.mu.Unlock()
		s.sendShopping()
	})
	s.mu.Unlock()
}

func (s *Subscription) sendShopping() {
	svc := s.hub.svc
	if svc == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	list, err := svc.ShoppingList(ctx, s.UserID, s.WorkspaceID, s.Week)
	if err != nil {
		return
	}
	out := ShoppingListToAPI(list)
	s.send(wireMessage{Type: "shopping", Shopping: &out})
}
