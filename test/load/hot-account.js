// Everyone pays one merchant at RATE a second: every transfer locks the same recipient account.
import { duration, login, moneyThresholds, summaryTrendStats, transfer, customers } from './lib.js';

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

// Customer 0 is the merchant; the rest pay it.
export default function (data) {
  const from = 1 + Math.floor(Math.random() * (customers - 1));
  transfer(data.tokens[from], 0);
}
