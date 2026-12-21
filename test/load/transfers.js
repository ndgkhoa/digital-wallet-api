// Steady transfers between seeded customers; thresholds are the latency objectives in docs/service-level-objectives.md.
import http from 'k6/http';
import { check } from 'k6';

const baseUrl = __ENV.BASE_URL || 'http://localhost:8080';
const customers = Number(__ENV.CUSTOMERS || 1000);
const rate = Number(__ENV.RATE || 200);
const duration = __ENV.DURATION || '10m';
const pin = '147258';
const password = 'seed-password-1';

export const options = {
  setupTimeout: '5m',
  scenarios: {
    transfers: {
      executor: 'constant-arrival-rate',
      rate,
      timeUnit: '1s',
      duration,
      preAllocatedVUs: 100,
      maxVUs: 500,
    },
  },
  thresholds: {
    'http_req_duration{name:create transfer}': ['p(99)<300'],
    'http_req_failed{name:create transfer}': ['rate<0.001'],
    checks: ['rate>0.999'],
  },
  summaryTrendStats: ['avg', 'p(50)', 'p(95)', 'p(99)', 'max'],
};

// clientIP spreads requests over addresses, as real clients behind a load balancer would arrive.
function clientIP() {
  return `10.${Math.floor(Math.random() * 256)}.${Math.floor(Math.random() * 256)}.${Math.floor(Math.random() * 254) + 1}`;
}

function phone(i) {
  return `091${String(i).padStart(7, '0')}`;
}

export function setup() {
  const tokens = [];
  for (let start = 0; start < customers; start += 50) {
    const batch = [];
    for (let i = start; i < Math.min(start + 50, customers); i++) {
      batch.push({
        method: 'POST',
        url: `${baseUrl}/v1/sessions`,
        body: JSON.stringify({ phone_number: phone(i), password }),
        params: { headers: { 'Content-Type': 'application/json', 'X-Forwarded-For': clientIP() } },
      });
    }
    for (const response of http.batch(batch)) {
      if (response.status !== 201) {
        throw new Error(`login failed with ${response.status}: ${response.body}; run make load-seed first`);
      }
      tokens.push(response.json('access_token'));
    }
  }
  return { tokens };
}

export default function (data) {
  const from = Math.floor(Math.random() * customers);
  let to = Math.floor(Math.random() * (customers - 1));
  if (to >= from) {
    to++;
  }
  const response = http.post(
    `${baseUrl}/v1/transfers`,
    JSON.stringify({ recipient: { phone_number: phone(to) }, amount: '1000', currency: 'VND' }),
    {
      tags: { name: 'create transfer' },
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${data.tokens[from]}`,
        'Idempotency-Key': crypto.randomUUID(),
        'Transaction-PIN': pin,
        'X-Forwarded-For': clientIP(),
      },
    },
  );
  check(response, { 'transfer completed': (r) => r.status === 201 });
}
