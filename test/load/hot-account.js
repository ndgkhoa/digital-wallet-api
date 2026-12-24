// Everyone pays the sample merchant at RATE a second; its sixteen receipt accounts spread the locks.
import { customers, duration, login, moneyThresholds, samples, summaryTrendStats, transfer } from './lib.js';

export const options = {
  setupTimeout: '5m',
  scenarios: {
    hot: {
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

// The merchant make seed creates.
const merchantPhone = samples.users.find((u) => u.key === 'merchant').phone;

export default function (data) {
  transfer(data.tokens[Math.floor(Math.random() * customers)], merchantPhone);
}
