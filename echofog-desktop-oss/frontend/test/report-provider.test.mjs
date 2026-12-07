import test from 'node:test';
import assert from 'node:assert/strict';
import { shared, issueQuery } from '../src/lib/reportshare.js';

const report = { version: '2.0.0', country: 'PL', provider: 'Example Net', text: 'app: 2.0.0\ncountry: PL\n' };

test('the provider is not in what is shared unless it is asked for', () => {
  assert.equal(shared(report, false), report.text);
  assert.ok(!issueQuery(report, false).toString().includes('Example'));
  assert.equal(issueQuery(report, false).get('country'), 'PL');
});

test('the provider asked for is in the text and in the form', () => {
  assert.equal(shared(report, true), 'app: 2.0.0\ncountry: PL\nprovider: Example Net\n');
  assert.equal(issueQuery(report, true).get('provider'), 'Example Net');
  assert.equal(issueQuery(report, true).get('log'), shared(report, true));
});

test('a report that knows no provider adds none', () => {
  assert.equal(shared({ ...report, provider: '' }, true), report.text);
});
