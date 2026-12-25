// k6 load test: many users reading a board and adding cards at once.
//
//   make load-test                       (API must be running: make dev)
//   k6 run -e VUS=100 loadtest/board.js  (more virtual users)
//
// Raise RATE_LIMIT_PER_MINUTE in .env first, or the rate limiter will
// (correctly!) answer 429 to most requests.
import http from 'k6/http';
import { check, sleep } from 'k6';

const API = __ENV.API || 'http://localhost:8080';
const VUS = Number(__ENV.VUS || 30);

export const options = {
  scenarios: {
    board_users: {
      executor: 'ramping-vus',
      stages: [
        { duration: '15s', target: VUS }, // ramp up
        { duration: '30s', target: VUS }, // hold
        { duration: '10s', target: 0 },   // ramp down
      ],
    },
  },
  thresholds: {
    http_req_failed: ['rate<0.01'],                       // < 1% errors
    'http_req_duration{name:get_board}': ['p(95)<200'],   // board reads: p95 < 200ms
    'http_req_duration{name:create_card}': ['p(95)<400'],
  },
};

const json = (token) => ({
  headers: { 'Content-Type': 'application/json', ...(token ? { Authorization: `Bearer ${token}` } : {}) },
});

// setup() runs once: create a user, workspace and board shared by all VUs.
export function setup() {
  const email = `load${Date.now()}@example.com`;
  const reg = http.post(`${API}/v1/auth/register`,
    JSON.stringify({ email, name: 'Load Tester', password: 'password123' }), json());
  check(reg, { 'registered': (r) => r.status === 201 });
  const token = reg.json('access_token');

  const ws = http.post(`${API}/v1/workspaces`, JSON.stringify({ name: 'Load test' }), json(token)).json();
  const board = http.post(`${API}/v1/workspaces/${ws.id}/boards`, JSON.stringify({ name: 'Load board' }), json(token)).json();
  const full = http.get(`${API}/v1/boards/${board.id}`, json(token)).json();
  return { token, boardId: board.id, listIds: full.lists.map((l) => l.id) };
}

export default function (data) {
  // Mostly reads (cache hits), sometimes writes (cache invalidations).
  const res = http.get(`${API}/v1/boards/${data.boardId}`, { ...json(data.token), tags: { name: 'get_board' } });
  check(res, { 'board 200': (r) => r.status === 200 });

  if (Math.random() < 0.2) {
    const list = data.listIds[Math.floor(Math.random() * data.listIds.length)];
    const created = http.post(`${API}/v1/lists/${list}/cards`,
      JSON.stringify({ title: `Card from VU ${__VU} iter ${__ITER}` }),
      { ...json(data.token), tags: { name: 'create_card' } });
    check(created, { 'card 201': (r) => r.status === 201 });
  }
  sleep(0.5);
}
