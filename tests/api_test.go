//go:build integration

package tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestAuthSessionLifecycle(t *testing.T) {
	c := newUser(t, "ada")

	var me struct {
		Email string `json:"email"`
	}
	c.mustDo("GET", "/v1/auth/me", nil, 200, &me)
	if me.Email != c.email {
		t.Fatalf("me.email = %q, want %q", me.Email, c.email)
	}

	// Refresh with the cookie gives a new access token.
	var res struct {
		AccessToken string `json:"access_token"`
	}
	c.mustDo("POST", "/v1/auth/refresh", nil, 200, &res)
	if res.AccessToken == "" {
		t.Fatal("expected an access token")
	}

	// After logout, the refresh cookie no longer works.
	c.mustDo("POST", "/v1/auth/logout", nil, 204, nil)
	if status, _, _ := c.do("POST", "/v1/auth/refresh", nil); status != http.StatusUnauthorized {
		t.Fatalf("refresh after logout: status %d, want 401", status)
	}
}

func TestEmailVerification(t *testing.T) {
	c := newUser(t, "vera")
	token := inbox.waitForLink(t, c.email, `verify-email\?token=([\w-]+)`)

	newClient(t).mustDo("POST", "/v1/auth/verify-email", map[string]any{"token": token}, 204, nil)
	// One-time token: the second use fails.
	newClient(t).mustDo("POST", "/v1/auth/verify-email", map[string]any{"token": token}, 400, nil)
}

// An outsider must not be able to read or change anything in a workspace
// they don't belong to, just by guessing IDs (IDOR).
func TestOutsiderCannotReachWorkspaceData(t *testing.T) {
	owner, outsider := newUser(t, "owner"), newUser(t, "outsider")
	wsID, b := setupBoard(owner)
	var c card
	owner.mustDo("POST", fmt.Sprintf("/v1/lists/%d/cards", b.Lists[0].ID), map[string]any{"title": "Secret"}, 201, &c)

	tests := []struct {
		method, path string
		body         any
	}{
		{"GET", fmt.Sprintf("/v1/workspaces/%d", wsID), nil},
		{"GET", fmt.Sprintf("/v1/workspaces/%d/boards", wsID), nil},
		{"GET", fmt.Sprintf("/v1/workspaces/%d/search?q=secret", wsID), nil},
		{"GET", fmt.Sprintf("/v1/boards/%d", b.ID), nil},
		{"GET", fmt.Sprintf("/v1/cards/%d", c.ID), nil},
		{"PATCH", fmt.Sprintf("/v1/cards/%d", c.ID), map[string]any{"version": 1, "title": "pwned"}},
		{"DELETE", fmt.Sprintf("/v1/cards/%d", c.ID), nil},
		{"POST", fmt.Sprintf("/v1/lists/%d/cards", b.Lists[0].ID), map[string]any{"title": "x"}},
		{"POST", fmt.Sprintf("/v1/workspaces/%d/invitations", wsID), map[string]any{"email": "a@b.co", "role": "admin"}},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			outsider.t = t
			if status, body, _ := outsider.do(tt.method, tt.path, tt.body); status != http.StatusNotFound {
				t.Errorf("status %d, want 404; body: %s", status, body)
			}
		})
	}
}

func TestRolesAndInvitations(t *testing.T) {
	owner, bob := newUser(t, "owner"), newUser(t, "bob")
	wsID, b := setupBoard(owner)

	owner.mustDo("POST", fmt.Sprintf("/v1/workspaces/%d/invitations", wsID),
		map[string]any{"email": bob.email, "role": "viewer"}, 201, nil)
	token := inbox.waitForLink(t, bob.email, `/invite/([\w-]+)`)
	bob.mustDo("POST", "/v1/invitations/"+token+"/accept", nil, 200, nil)

	// Viewer: can read, cannot write.
	bob.mustDo("GET", fmt.Sprintf("/v1/boards/%d", b.ID), nil, 200, nil)
	bob.mustDo("POST", fmt.Sprintf("/v1/lists/%d/cards", b.Lists[0].ID), map[string]any{"title": "x"}, 403, nil)

	// Promote to member: can now write, but still cannot delete the board.
	owner.mustDo("PATCH", fmt.Sprintf("/v1/workspaces/%d/members/%d", wsID, bob.id), map[string]any{"role": "member"}, 204, nil)
	bob.mustDo("POST", fmt.Sprintf("/v1/lists/%d/cards", b.Lists[0].ID), map[string]any{"title": "x"}, 201, nil)
	bob.mustDo("DELETE", fmt.Sprintf("/v1/boards/%d", b.ID), nil, 403, nil)
}

// Two people save the same card at the same moment with the same version:
// exactly one wins, the other gets 409 instead of silently overwriting.
func TestConcurrentCardEditsConflict(t *testing.T) {
	owner := newUser(t, "owner")
	_, b := setupBoard(owner)
	var c card
	owner.mustDo("POST", fmt.Sprintf("/v1/lists/%d/cards", b.Lists[0].ID), map[string]any{"title": "Card"}, 201, &c)

	const editors = 10
	statuses := make([]int, editors)
	var wg sync.WaitGroup
	for i := range editors {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses[i], _, _ = owner.do("PATCH", fmt.Sprintf("/v1/cards/%d", c.ID),
				map[string]any{"version": c.Version, "description": fmt.Sprintf("edit %d", i)})
		}()
	}
	wg.Wait()

	ok, conflict := 0, 0
	for _, s := range statuses {
		switch s {
		case 200:
			ok++
		case 409:
			conflict++
		}
	}
	if ok != 1 || conflict != editors-1 {
		t.Fatalf("got %d OK and %d conflicts (%v); want 1 and %d", ok, conflict, statuses, editors-1)
	}
}

// Many concurrent moves must leave every card present exactly once, with
// distinct positions (row locks serialize moves within a list).
func TestConcurrentCardMovesKeepOrderConsistent(t *testing.T) {
	owner := newUser(t, "mover")
	_, b := setupBoard(owner)
	todo, doing := b.Lists[0].ID, b.Lists[1].ID

	const n = 20
	ids := make([]uint, n)
	for i := range n {
		var c card
		owner.mustDo("POST", fmt.Sprintf("/v1/lists/%d/cards", todo), map[string]any{"title": fmt.Sprint(i)}, 201, &c)
		ids[i] = c.ID
	}

	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			target := todo
			if i%2 == 0 {
				target = doing
			}
			if status, body, _ := owner.do("POST", fmt.Sprintf("/v1/cards/%d/move", id),
				map[string]any{"list_id": target, "index": i % 3}); status != 200 {
				t.Errorf("move: status %d: %s", status, body)
			}
		}()
	}
	wg.Wait()

	var after board
	owner.mustDo("GET", fmt.Sprintf("/v1/boards/%d", b.ID), nil, 200, &after)
	seen := map[uint]bool{}
	for _, l := range after.Lists {
		positions := map[float64]bool{}
		for _, c := range l.Cards {
			if seen[c.ID] {
				t.Errorf("card %d appears twice", c.ID)
			}
			if positions[c.Position] {
				t.Errorf("duplicate position %v in list %s", c.Position, l.Name)
			}
			seen[c.ID], positions[c.Position] = true, true
		}
	}
	if len(seen) != n {
		t.Fatalf("found %d cards after moves, want %d", len(seen), n)
	}
}

func TestIdempotencyKeyPreventsDuplicates(t *testing.T) {
	owner := newUser(t, "idem")
	_, b := setupBoard(owner)
	path := fmt.Sprintf("/v1/lists/%d/cards", b.Lists[0].ID)

	_, first, _ := owner.do("POST", path, map[string]any{"title": "Once"}, "Idempotency-Key", "abc-123")
	_, second, h := owner.do("POST", path, map[string]any{"title": "Once"}, "Idempotency-Key", "abc-123")
	if string(first) != string(second) || h.Get("Idempotent-Replayed") != "true" {
		t.Fatalf("second response should replay the first:\n%s\n%s", first, second)
	}

	var after board
	owner.mustDo("GET", fmt.Sprintf("/v1/boards/%d", b.ID), nil, 200, &after)
	if got := len(after.Lists[0].Cards); got != 1 {
		t.Fatalf("list has %d cards, want 1", got)
	}
}

// A change made by one user reaches another user's open WebSocket.
func TestRealtimeEvents(t *testing.T) {
	owner, viewer := newUser(t, "rt-owner"), newUser(t, "rt-viewer")
	wsID, b := setupBoard(owner)
	owner.mustDo("POST", fmt.Sprintf("/v1/workspaces/%d/invitations", wsID),
		map[string]any{"email": viewer.email, "role": "viewer"}, 201, nil)
	viewer.mustDo("POST", "/v1/invitations/"+inbox.waitForLink(t, viewer.email, `/invite/([\w-]+)`)+"/accept", nil, 200, nil)

	wsURL := strings.Replace(server.URL, "http", "ws", 1) + fmt.Sprintf("/v1/boards/%d/ws?token=%s", b.ID, viewer.token)
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": {"http://frontend.test"}})
	if err != nil {
		t.Fatalf("dial websocket: %v", err)
	}
	defer conn.Close()

	// Bad origin is rejected (cross-site WebSocket hijacking protection).
	if _, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": {"http://evil.test"}}); err == nil {
		t.Error("expected a connection from a foreign origin to be rejected")
	}

	owner.mustDo("POST", fmt.Sprintf("/v1/lists/%d/cards", b.Lists[0].ID), map[string]any{"title": "Live!"}, 201, nil)

	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("did not receive card.created: %v", err)
		}
		var ev struct {
			Type string         `json:"type"`
			Data map[string]any `json:"data"`
		}
		_ = json.Unmarshal(msg, &ev)
		if ev.Type == "card.created" {
			if ev.Data["title"] != "Live!" {
				t.Fatalf("event data = %v", ev.Data)
			}
			return
		}
	}
}
