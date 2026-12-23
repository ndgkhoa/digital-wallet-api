// Steady transfers between random customers at RATE a second.
import { duration, login, moneyThresholds, phone, randomPair, summaryTrendStats, transfer } from './lib.js';

export const options = {
  setupTimeout: '5m',
  scenarios: {
    transfers: {
      executor: 'constant-arrival-rate',
      rate: Number(__ENV.RATE || 200),
      timeUnit: '1s',
      duration,
      preAllocatedVUs: 100,
      maxVUs: 500,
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
