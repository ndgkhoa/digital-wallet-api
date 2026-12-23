// Withdrawals through the API and deposits at the bank, which calls back twice and late.
import http from 'k6/http';
import { check } from 'k6';
import { bankUrl, baseUrl, clientIP, duration, login, summaryTrendStats, withdraw, customers } from './lib.js';

export const options = {
  setupTimeout: '5m',
  scenarios: {
    withdrawals: {
      executor: 'constant-arrival-rate',
      exec: 'withdrawals',
      rate: Number(__ENV.WITHDRAWAL_RATE || 20),
      timeUnit: '1s',
      duration,
      preAllocatedVUs: 20,
      maxVUs: 100,
    },
    deposits: {
      executor: 'constant-arrival-rate',
      exec: 'deposits',
      rate: Number(__ENV.DEPOSIT_RATE || 20),
      timeUnit: '1s',
      duration,
      preAllocatedVUs: 20,
      maxVUs: 100,
    },
  },
  thresholds: {
    'http_req_duration{name:create withdrawal}': ['p(99)<300'],
    'http_req_failed{name:create withdrawal}': ['rate<0.001'],
    'http_req_failed{name:bank deposit}': ['rate<0.001'],
    checks: ['rate>0.999'],
  },
  summaryTrendStats,
};

export function setup() {
  const tokens = login();
  const references = tokens.map((token) =>
    http.get(`${baseUrl}/v1/wallets/me/deposit-reference`, {
      headers: { Authorization: `Bearer ${token}`, 'X-Forwarded-For': clientIP() },
    }).json('reference'),
  );
  return { tokens, references };
}

export function withdrawals(data) {
  withdraw(data.tokens[Math.floor(Math.random() * customers)]);
}

// deposits ask the simulator for money arriving; its callbacks reach the wallet twice, late.
export function deposits(data) {
  const reference = data.references[Math.floor(Math.random() * customers)];
  const response = http.post(`${bankUrl}/v1/deposits`, JSON.stringify({ reference, amount: 50000, currency: 'VND' }), {
    tags: { name: 'bank deposit' },
    headers: { 'Content-Type': 'application/json', 'Bank-Simulate': 'duplicate-callback,late-callback=2s' },
  });
  check(response, { 'deposit recorded at the bank': (r) => r.status === 201 });
}
