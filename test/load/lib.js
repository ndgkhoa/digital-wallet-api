// Shared by every scenario: seeded customers, their sessions and one transfer or withdrawal.
import http from 'k6/http';
import { check } from 'k6';

export const baseUrl = __ENV.BASE_URL || 'http://localhost:8080';
export const bankUrl = __ENV.BANK_URL || 'http://localhost:8090';
export const customers = Number(__ENV.CUSTOMERS || 1000);
export const duration = __ENV.DURATION || '10m';
// ACK_LOG prints every acknowledged transfer, so a chaos run can check each one exists exactly once.
const ackLog = __ENV.ACK_LOG === '1';
// The seeded users' password, PIN and phone numbers, from the data the seed command uses.
export const samples = JSON.parse(open('../../internal/sample/data.json'));
const pin = samples.pin;
const password = samples.password;

// The latency and error objectives of moving money, from docs/service-level-objectives.md.
export const moneyThresholds = {
  'http_req_duration{name:create transfer}': ['p(99)<300'],
  'http_req_failed{name:create transfer}': ['rate<0.001'],
};

export const summaryTrendStats = ['avg', 'p(50)', 'p(95)', 'p(99)', 'max'];

// clientIP fakes many clients, as behind a load balancer.
export function clientIP() {
  return `10.${Math.floor(Math.random() * 256)}.${Math.floor(Math.random() * 256)}.${Math.floor(Math.random() * 254) + 1}`;
}

export function phone(i) {
  return `${samples.load_customers.phone_prefix}${String(i).padStart(7, '0')}`;
}

// login signs every seeded customer in, fifty at a time.
export function login() {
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
        throw new Error(`login failed with ${response.status}: ${response.body}; run make load-up first`);
      }
      tokens.push(response.json('access_token'));
    }
  }
  return tokens;
}

function moneyHeaders(token) {
  return {
    'Content-Type': 'application/json',
    Authorization: `Bearer ${token}`,
    'Idempotency-Key': crypto.randomUUID(),
    'Transaction-PIN': pin,
    'X-Forwarded-For': clientIP(),
  };
}

// transfer sends 1,000 VND; a refusal for lack of money is an answer, not a failure.
// transfer pays 1,000 VND to a phone number; tags label the request for a threshold.
export function transfer(token, recipientPhone, tags = {}) {
  const response = http.post(
    `${baseUrl}/v1/transfers`,
    JSON.stringify({ recipient: { phone_number: recipientPhone }, amount: '1000', currency: 'VND' }),
    { tags: { name: 'create transfer', ...tags }, headers: moneyHeaders(token), responseCallback: http.expectedStatuses(201, 422) },
  );
  const answered = check(response, { 'transfer answered': (r) => r.status === 201 || r.status === 422 });
  if (!answered) {
    console.warn(`transfer answered ${response.status}: ${response.body}`);
  }
  if (ackLog && response.status === 201) {
    console.log(`ack ${response.json('id')}`);
  }
  return response;
}

export function withdraw(token) {
  const response = http.post(
    `${baseUrl}/v1/withdrawals`,
    JSON.stringify({ amount: '10000', currency: 'VND', bank_account: { account_number: '0123456789' } }),
    { tags: { name: 'create withdrawal' }, headers: moneyHeaders(token), responseCallback: http.expectedStatuses(202, 422) },
  );
  check(response, { 'withdrawal accepted': (r) => r.status === 202 || r.status === 422 });
  return response;
}

// randomPair picks two different customers, the first sending.
export function randomPair() {
  const from = Math.floor(Math.random() * customers);
  let to = Math.floor(Math.random() * (customers - 1));
  if (to >= from) {
    to++;
  }
  return [from, to];
}
