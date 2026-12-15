import assert from 'node:assert/strict';
import test from 'node:test';
import {workloads} from './cases.mjs';
import {elapsedMs, measure} from './measure.mjs';

const task = {name: 'test', input: 'x', expected: 'y\n'};
const result = (ms, wall = ms + 10) => ({
  stdout: Buffer.from(task.expected), stderr: `\n[soli stats] elapsed=${ms}ms vm_calls=1\n`, processMs: wall,
});
const config = {pairs: 4, warmup: 0, threshold: 10};

test('parses a single complete Go duration and rejects missing or ambiguous stats', () => {
  const line = d => `[soli stats] elapsed=${d}\n`;
  assert.equal(elapsedMs(line('84µs')), 0.084);
  assert.equal(elapsedMs(line('0.125ms')), 0.125);
  assert.equal(elapsedMs(line('1.123456s')), 1123.456);
  assert.equal(elapsedMs(line('1m2.5s')), 62500);
  for (const s of ['', line('0s'), line('1x'), line('14ms') + line('1s')])
    assert.throws(() => elapsedMs(s));
});

test('alternates launch order and excludes warmups from both clocks', () => {
  const calls = [];
  const report = measure(task, {...config, warmup: 1}, (build, input) => {
    calls.push(build === 'baseline' ? 'A' : 'B');
    assert.equal(input.toString(), task.input);
    if (calls.length <= 2) return result(1000);
    return result(build === 'baseline' ? 100 : 125, 150);
  });
  assert.equal(calls.join(''), 'BA' + 'ABBAABBA');
  assert.deepEqual(report.samples.map(s => s.order), ['AB', 'BA', 'AB', 'BA']);
  assert.equal(report.elapsedMs.medianRatio, 1.25);
  assert.equal(report.elapsedMs.medianDeltaMs, 25);
  assert.equal(report.elapsedMs.soli, 125);
  assert.equal(report.processMs.regression, false);
  assert.equal(report.regression, true);
});

test('checks the oracle on every run even if both versions make the same error', () => {
  for (let wrong = 0; wrong < 10; wrong++) {
    let call = 0;
    assert.throws(() => measure(task, {...config, warmup: 1}, () => {
      const sample = result(20);
      if (call++ === wrong) sample.stdout = Buffer.from('y');
      return sample;
    }), /output mismatch/);
  }
});

test('requires persistent relative and absolute slowdowns in both orders', () => {
  function compare(slow, base = 100) {
    let i = 0;
    return measure(task, {...config, pairs: slow.length},
      build => result(1, build === 'baseline' ? base : slow[i++]));
  }
  assert.equal(compare([300, 99, 100, 98]).regression, false); // Single outlier.
  assert.equal(compare([120, 120, 120, 80]).regression, false); // BA median is 1.
  assert.equal(compare([110, 110, 110, 110]).regression, false); // Exact threshold.
  assert.equal(compare([3, 3, 3, 3], 1).regression, false); // Only 2 ms.
  const slower = compare([140, 140, 140, 90]);
  assert.equal(slower.processMs.overThreshold, 3);
  assert.equal(slower.processMs.regression, true);
  assert.equal(slower.elapsedMs.regression, false);
  assert.equal(slower.regression, true);
});

test('aggregates pair ratios independently from absolute medians', () => {
  const before = [10, 20, 70, 80], after = [20, 20, 140, 80];
  const report = measure(task, config, build => result((build === 'baseline' ? before : after).shift()));
  assert.equal(report.elapsedMs.baseline, 45);
  assert.equal(report.elapsedMs.soli, 50);
  assert.equal(report.elapsedMs.medianRatio, 1.5);
});

test('quick fixtures exercise the same keys, ordering, records and XML projections', () => {
  const [freq, sort, json, schema, validate, query] = workloads(true);
  const counts = new Map();
  for (const key of freq.input.trimEnd().split('\n')) counts.set(key, (counts.get(key) ?? 0) + 1);
  assert.equal(counts.size, freq.n);
  assert.equal(freq.expected, [...counts].sort((a, b) => b[1] - a[1]).slice(0, 10)
    .map(([k, v]) => `${v}\t${k}\n`).join(''));
  const input = sort.input.trimEnd().split('\n');
  const ordered = sort.expected.trimEnd().split('\n');
  assert.equal(ordered.length, sort.n);
  for (const [i, row] of ordered.entries()) {
    const [a, b, seq] = row.split(',');
    assert.equal(input[seq], row);
    if (!i) continue;
    const [p, q, prev] = ordered[i - 1].split(',');
    assert.ok(+a > +p || (a === p && (b < q || (b === q && +seq > +prev))));
  }
  assert.deepEqual(JSON.parse(json.input), JSON.parse(json.expected));
  assert.equal(JSON.parse(schema.input).length, schema.n);
  assert.equal(validate.input, query.input);
  assert.equal(query.expected, Array.from(query.input.matchAll(/<name>(\w+)<\/name>/g),
    ([, name]) => name + '\n').join(''));
  assert.equal(validate.expected, `elements=${2 * validate.n + 1} max_depth=3 namespaces=1\n`);
});

test('grapheme width fixture matches the mixed cluster counts', () => {
  const segmenter = new Intl.Segmenter('en', {granularity: 'grapheme'});
  for (const quick of [false, true]) {
    const t = workloads(quick).find(x => x.name === 'grapheme');
    const line = t.input.split('\n', 1)[0];
    assert.equal(t.input, (line + '\n').repeat(t.n));
    assert.equal([...segmenter.segment(line)].length, 20);
    assert.equal([...line].length, 28);
    assert.equal(Buffer.byteLength(line), 61);
    assert.equal(t.expected, '26\t20\t28\t61\n'.repeat(t.n));
  }
});
