// A spike: 100 transfers a second, three times more for a minute, then back. The objectives still hold.
import { login, moneyThresholds, phone, randomPair, summaryTrendStats, transfer } from './lib.js';

export const options = {
  setupTimeout: '5m',
  scenarios: {
    spike: {
      executor: 'ramping-arrival-rate',
      startRate: 100,
      timeUnit: '1s',
      preAllocatedVUs: 200,
      maxVUs: 1000,
      stages: [
        { target: 100, duration: '1m' },
        { target: 600, duration: '30s' },
        { target: 600, duration: '1m' },
        { target: 100, duration: '30s' },
        { target: 100, duration: '1m' },
      ],
    },
  },
  thresholds: { ...moneyThresholds, checks: ['rate>0.999'] },
  summaryTrendStats,
};

export function setup() {
  return { tokens: login() };
}

export default function (data) {
  const [from, to] = randomPair();
  transfer(data.tokens[from], phone(to));
}
