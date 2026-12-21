package plugin

import (
	"bytes"
	"context"
	"os/exec"
	"testing"
	"time"
)

func TestPicaPeakHostNormalizer(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node on PATH")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "-e", picaPeakHostJS)
	cmd.Stdin = bytes.NewReader(hostJS)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

const picaPeakHostJS = `
const assert = require('node:assert/strict')
const fs = require('node:fs')
const vm = require('node:vm')
const source = fs.readFileSync(0, 'utf8')
const start = source.indexOf('function peakOf(v)')
const end = source.indexOf('// providers lists each provider', start)
assert.ok(start >= 0 && end > start, 'peakOf exists in host.js')
const context = vm.createContext({ Intl, Date, Number, Object, Array, String, RegExp, Math })
vm.runInContext(source.slice(start, end), context)
context.value = null
const normalize = (v) => {
  context.value = v
  return vm.runInContext('peakOf(value)', context)
}

const win = { days: ['mon', 'tue', 'wed', 'thu', 'fri'], start: '01:00', end: '04:00' }
const valid = normalize({ multiplier: 2, windows: [win] })
assert.deepEqual(valid, { multiplier: 2, windows: [{ days: ['mon', 'tue', 'wed', 'thu', 'fri'], start: '01:00', end: '04:00' }] })
assert.ok(!Object.prototype.hasOwnProperty.call(valid, 'timezone'), 'omitted timezone must stay omitted')

const normalized = normalize({
  multiplier: 3,
  timezone: ' Asia/Shanghai ',
  windows: [{ days: ['MON', 'mon', 'tue'], start: ' 14:00 ', end: '18:00' }],
  excludeDates: ['2026-10-05', '2026-10-05'],
})
assert.deepEqual(normalized, {
  multiplier: 3,
  timezone: 'Asia/Shanghai',
  windows: [{ days: ['mon', 'tue'], start: '14:00', end: '18:00' }],
  excludeDates: ['2026-10-05'],
})

const bad = [
  null, undefined, 'peak', [], {},
  { multiplier: '2', windows: [win] },
  { multiplier: 1, windows: [win] },
  { multiplier: 1001, windows: [win] },
  { multiplier: 2, windows: [win], unknown: true },
  { multiplier: 2, timezone: 'Local', windows: [win] },
  { multiplier: 2, timezone: 'UTC+8', windows: [win] },
  { multiplier: 2, timezone: 'Mars/Olympus', windows: [win] },
  { multiplier: 2, windows: [] },
  { multiplier: 2, windows: [{ days: [], start: '01:00', end: '04:00' }] },
  { multiplier: 2, windows: [{ days: ['monday'], start: '01:00', end: '04:00' }] },
  { multiplier: 2, windows: [{ days: ['mon'], start: '01:00', end: '04:00', extra: 1 }] },
  { multiplier: 2, windows: [{ days: ['mon'], start: '1:00', end: '04:00' }] },
  { multiplier: 2, windows: [{ days: ['mon'], start: '01:00', end: '24:00' }] },
  { multiplier: 2, windows: [{ days: ['mon'], start: '04:00', end: '04:00' }] },
  { multiplier: 2, windows: [{ days: ['mon'], start: '04:00', end: '01:00' }] },
  { multiplier: 2, windows: [win], excludeDates: ['2026-02-30'] },
  { multiplier: 2, windows: [win], excludeDates: ['2026-1-1'] },
  { multiplier: 2, windows: [win], excludeDates: '2026-10-05' },
]
for (const value of bad) assert.equal(normalize(value), undefined, 'invalid peak must be dropped: ' + JSON.stringify(value))
console.log('ok')
`
