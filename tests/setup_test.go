//go:build integration

// Package tests holds integration tests: they start real Postgres and Redis
// containers (testcontainers-go), run the whole app in-process and talk to
// it over HTTP and WebSocket, just like the frontend does.
//
// Run with: make test-integration
package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"regexp"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/wiz-jayyy/TeamBoard-be/internal/app"
	"github.com/wiz-jayyy/TeamBoard-be/internal/config"
	"github.com/wiz-jayyy/TeamBoard-be/internal/mailer"
)

var (
	server *httptest.Server
	inbox  = &captureMailer{}
	seq    atomic.Int64
)

// captureMailer stores emails in memory instead of sending them.
type captureMailer struct {
	mu   sync.Mutex
	msgs []mailer.Message
}

func (m *captureMailer) Send(_ context.Context, msg mailer.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.msgs = append(m.msgs, msg)
	return nil
}

// waitForLink waits for an email to `to` and returns the first match of pattern.
func (m *captureMailer) waitForLink(t *testing.T, to, pattern string) string {
	t.Helper()
	re := regexp.MustCompile(pattern)
	for i := 0; i < 100; i++ {
		m.mu.Lock()
		for _, msg := range m.msgs {
			if msg.To == to {
				if match := re.FindStringSubmatch(msg.Text); match != nil {
					m.mu.Unlock()
					return match[1]
				}
			}
		}
		m.mu.Unlock()
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("no email to %s matching %q", to, pattern)
	return ""
}

func TestMain(m *testing.M) {
	ctx := context.Background()

	pg, err := tcpostgres.Run(ctx, "postgres:17-alpine",
		tcpostgres.WithDatabase("teamboard"), tcpostgres.WithUsername("test"), tcpostgres.WithPassword("test"),
		testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").
			WithOccurrence(2).WithStartupTimeout(60*time.Second)),
	)
	if err != nil {
		log.Fatalf("start postgres: %v", err)
	}
	rd, err := tcredis.Run(ctx, "redis:7-alpine")
	if err != nil {
		log.Fatalf("start redis: %v", err)
	}
	dbURL, _ := pg.ConnectionString(ctx, "sslmode=disable")
	redisURL, _ := rd.ConnectionString(ctx)

	cfg := config.Config{
		Env: "test", APIURL: "http://test", FrontendURL: "http://frontend.test",
		CORSOrigins: []string{"http://frontend.test"},
		DatabaseURL: dbURL, DBMaxOpenConns: 20, DBMaxIdleConns: 5, MigrateOnStart: true,
		RedisURL:  redisURL,
		JWTSecret: "integration-test-secret-at-least-32-chars", AccessTokenTTL: 15 * time.Minute,
		RefreshTokenTTL: time.Hour, CookieSameSite: "lax",
		S3Endpoint: "http://127.0.0.1:1", S3PublicEndpoint: "http://127.0.0.1:1", S3Region: "us-east-1",
		S3Bucket: "test", S3AccessKey: "x", S3SecretKey: "x", MaxUploadBytes: 1 << 20,
		EmbeddedWorker: true, WorkerConcurrency: 2,
		RateLimitPerMinute: 100000, AuthRateLimitPerMinute: 100000,
	}

	a, err := app.New(ctx, cfg, app.Options{Mailer: inbox})
	if err != nil {
		log.Fatalf("build app: %v", err)
	}
	bg, cancel := context.WithCancel(ctx)
	a.RunBackground(bg)
	server = httptest.NewServer(a.Router)

	code := m.Run()

	server.Close()
	cancel()
	a.Close(ctx)
	_ = pg.Terminate(ctx)
	_ = rd.Terminate(ctx)
	os.Exit(code)
}

// ---------- tiny HTTP client ----------

type client struct {
	t     *testing.T
	http  *http.Client
	token string
	email string
	id    uint
}

func newClient(t *testing.T) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, http: &http.Client{Jar: jar}}
}

// newUser registers a fresh user and returns a logged-in client.
func newUser(t *testing.T, name string) *client {
	t.Helper()
	c := newClient(t)
	c.email = fmt.Sprintf("%s%d@example.com", name, seq.Add(1))
	var res struct {
		AccessToken string `json:"access_token"`
		User        struct {
			ID uint `json:"id"`
		} `json:"user"`
	}
	c.mustDo("POST", "/v1/auth/register", map[string]any{"email": c.email, "name": name, "password": "password123"}, 201, &res)
	c.token, c.id = res.AccessToken, res.User.ID
	return c
}

func (c *client) do(method, path string, body any, headers ...string) (int, []byte, http.Header) {
	c.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, server.URL+path, r)
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, data, res.Header
}

// mustDo fails the test unless the response has the wanted status; it decodes
// the JSON body into out (if out is not nil).
func (c *client) mustDo(method, path string, body any, want int, out any) {
	c.t.Helper()
	status, data, _ := c.do(method, path, body)
	if status != want {
		c.t.Fatalf("%s %s: status %d, want %d; body: %s", method, path, status, want, data)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			c.t.Fatalf("decode %s: %v; body: %s", path, err, data)
		}
	}
}

// ---------- shared fixtures ----------

type board struct {
	ID    uint `json:"id"`
	Lists []struct {
		ID    uint   `json:"id"`
		Name  string `json:"name"`
		Cards []card `json:"cards"`
	} `json:"lists"`
}

type card struct {
	ID       uint    `json:"id"`
	ListID   uint    `json:"list_id"`
	Title    string  `json:"title"`
	Position float64 `json:"position"`
	Version  int     `json:"version"`
}

// setupBoard creates a workspace and a board owned by c.
func setupBoard(c *client) (wsID uint, b board) {
	var ws struct {
		ID uint `json:"id"`
	}
	c.mustDo("POST", "/v1/workspaces", map[string]any{"name": "Team"}, 201, &ws)
	var created struct {
		ID uint `json:"id"`
	}
	c.mustDo("POST", fmt.Sprintf("/v1/workspaces/%d/boards", ws.ID), map[string]any{"name": "Board"}, 201, &created)
	c.mustDo("GET", fmt.Sprintf("/v1/boards/%d", created.ID), nil, 200, &b)
	return ws.ID, b
}
