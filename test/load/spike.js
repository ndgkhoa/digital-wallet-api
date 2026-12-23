// A spike: RATE transfers a second, three times more for a minute, then back.
// Nothing may fail during the spike, and once it is over latency must return to the objective.
import exec from 'k6/execution';
import { login, moneyThresholds, phone, randomPair, summaryTrendStats, transfer } from './lib.js';

const base = Number(__ENV.RATE || 200);
// Recovery starts 30 s after the rate is back to base, at 3m30s.
const recoveryStartsMs = 210_000;

export const options = {
  setupTimeout: '5m',
  scenarios: {
    spike: {
      executor: 'ramping-arrival-rate',
      startRate: base,
      timeUnit: '1s',
      preAllocatedVUs: 200,
      maxVUs: 1000,
      stages: [
        { target: base, duration: '1m' },
        { target: base * 3, duration: '30s' },
        { target: base * 3, duration: '1m' },
        { target: base, duration: '30s' },
        { target: base, duration: '2m' },
      ],
    },
  },
  thresholds: {
    'http_req_duration{name:create transfer,phase:recovery}': moneyThresholds['http_req_duration{name:create transfer}'],
    'http_req_failed{name:create transfer}': moneyThresholds['http_req_failed{name:create transfer}'],
    checks: ['rate>0.999'],
  },
  summaryTrendStats,
};

export function setup() {
  return { tokens: login() };
}

export default function (data) {
  const [from, to] = randomPair();
  const phase = Date.now() - exec.scenario.startTime >= recoveryStartsMs ? 'recovery' : 'load';
  transfer(data.tokens[from], phone(to), { phase });
}
