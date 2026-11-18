import test from 'node:test'
import assert from 'node:assert/strict'
import call from '../src/lib/i18n/ns/call.js'

// MSG-STAGE-1 R28: the texts of the stage exist in ru and en under the same keys, with the same placeholders, and the Russian ones
// speak of the person in a neutral form (no past-tense forms that name a gender)
const keys = (lang) => Object.keys(call[lang]).filter((k) => k.startsWith('call.stage.')).sort()
const holes = (s) => (s.match(/\{[a-zA-Z]+\}/g) || []).sort().join()

test('stage keys are the same in ru and en', () => {
  assert.ok(keys('en').length >= 15)
  assert.deepEqual(keys('ru'), keys('en'))
})

test('stage placeholders are the same in ru and en', () => {
  for (const k of keys('en')) assert.equal(holes(call.ru[k]), holes(call.en[k]), k)
})

test('stage texts in ru name no gender', () => {
  for (const k of keys('ru')) assert.doesNotMatch(call.ru[k], /(ла|лся|лась)\b/, k)
})
