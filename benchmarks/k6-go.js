import http from 'k6/http';
import { check, sleep } from 'k6';
import { SharedArray } from 'k6/data';

const users = new SharedArray('users', () => JSON.parse(open('./loadtest_users.json')));
const items = new SharedArray('items', () => JSON.parse(open('./loadtest_items.json')));

const BASE_URL = __ENV.BASE_URL || 'http://videotv-go-nginx';

export const options = {
  scenarios: {
    catalog_home: {
      executor: 'ramping-vus',
      exec: 'browseHome',
      startVUs: 10,
      stages: [
        { duration: '30s', target: 50 },
        { duration: '30s', target: 100 },
        { duration: '20s', target: 0 },
      ],
    },
    playback_progress: {
      executor: 'ramping-vus',
      exec: 'watchAndProgress',
      startTime: '10s',
      startVUs: 10,
      stages: [
        { duration: '30s', target: 50 },
        { duration: '30s', target: 100 },
        { duration: '20s', target: 0 },
      ],
    },
  },
  thresholds: {
    http_req_failed: ['rate<0.01'],
    'http_req_duration{endpoint:home}': ['p(95)<500'],
    'http_req_duration{endpoint:progress}': ['p(95)<300'],
  },
};

function getCreds() {
  const u = users[(__VU - 1) % users.length];
  return {
    headers: {
      Accept: 'application/json',
      'Content-Type': 'application/json',
      Authorization: `Bearer ${u.token}`,
      'X-Profile-Id': u.profile_id,
    },
    profileId: u.profile_id,
  };
}

export function browseHome() {
  const { headers } = getCreds();
  const res = http.get(`${BASE_URL}/api/home`, {
    headers,
    tags: { endpoint: 'home' },
  });
  check(res, { 'home 200': (r) => r.status === 200 });
  sleep(1);
}

export function watchAndProgress() {
  const { headers, profileId } = getCreds();
  const itemId = items[(__VU + __ITER) % items.length];

  const streamRes = http.get(`${BASE_URL}/api/stream/${itemId}`, {
    headers,
    tags: { endpoint: 'stream' },
  });
  check(streamRes, { 'stream 200': (r) => r.status === 200 });

  const progRes = http.post(
    `${BASE_URL}/api/progress`,
    JSON.stringify({
      profile_id: profileId,
      jellyfin_item_id: itemId,
      position_seconds: 120 + __ITER * 15,
      percentage: 15.5,
      is_paused: false,
    }),
    { headers, tags: { endpoint: 'progress' } }
  );
  check(progRes, { 'progress 200': (r) => r.status === 200 });

  sleep(5);
}
