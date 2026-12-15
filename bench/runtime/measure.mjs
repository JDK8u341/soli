import {createHash} from 'node:crypto';

export const sha256 = data => createHash('sha256').update(data).digest('hex');

// Go prints elapsed as a time.Duration rounded to the nearest microsecond.
export function elapsedMs(stderr) {
  const lines = stderr.split(/\r?\n/).filter(s => s.startsWith('[soli stats] '));
  const match = lines[0]?.match(/ elapsed=(?:(\d+)m)?(\d+(?:\.\d+)?)(ns|µs|us|ms|s)(?: |$)/);
  if (lines.length !== 1 || !match) throw Error('Expected one --stats line with elapsed time');
  const [, minutes, value, unit] = match;
  const scale = {ns: 1e-6, 'µs': 1e-3, us: 1e-3, ms: 1, s: 1000};
  const ms = Number(minutes ?? 0) * 60_000 + Number(value) * scale[unit];
  if (!(ms > 0 && Number.isFinite(ms))) throw Error('Invalid elapsed time');
  return ms;
}

function median(xs) {
  const ordered = xs.toSorted((a, b) => a - b);
  const mid = Math.floor(ordered.length / 2);
  return xs.length % 2 ? ordered[mid] : (ordered[mid - 1] + ordered[mid]) / 2;
}

// Pair first, then take medians. A measured slowdown must survive both
// launch orders, a minimum absolute cost and a consistent relative change.
function summarize(rows, metric, threshold) {
  const limit = 1 + threshold / 100;
  const ratios = rows.map(row => row.ratio[metric]);
  const medianAB = median(rows.filter(r => r.order === 'AB').map(r => r.ratio[metric]));
  const medianBA = median(rows.filter(r => r.order === 'BA').map(r => r.ratio[metric]));
  const overThreshold = ratios.filter(r => r > limit).length;
  const medianDeltaMs = median(rows.map(r => r.soli[metric] - r.baseline[metric]));
  return {
    baseline: median(rows.map(r => r.baseline[metric])),
    soli: median(rows.map(r => r.soli[metric])),
    medianRatio: median(ratios), medianDeltaMs, medianAB, medianBA, overThreshold,
    regression: medianDeltaMs > 2 && overThreshold >= 0.75 * rows.length &&
      medianAB > limit && medianBA > limit,
  };
}

export function measure(task, {warmup, pairs, threshold}, run) {
  const {name, command, args, n} = task;
  const input = Buffer.from(task.input);
  const outputSha256 = sha256(task.expected);
  const samples = [];
  for (let i = -warmup; i < pairs; i++) {
    const first = i % 2 === 0;
    const row = {order: first ? 'AB' : 'BA'};
    for (const build of first ? ['baseline', 'soli'] : ['soli', 'baseline']) {
      const {stdout, stderr, processMs} = run(build, input);
      const actual = sha256(stdout);
      if (actual !== outputSha256) {
        const trial = i < 0 ? 'warmup ' + (i + warmup + 1) : 'pair ' + (i + 1);
        throw Error(`${name} ${build} output mismatch at ${trial}, expected SHA-256 ${outputSha256}, got ${actual}`);
      }
      row[build] = {processMs, elapsedMs: elapsedMs(stderr), stats: stderr.trim()};
    }
    if (i < 0) continue;
    row.ratio = {
      processMs: row.soli.processMs / row.baseline.processMs,
      elapsedMs: row.soli.elapsedMs / row.baseline.elapsedMs,
    };
    samples.push(row);
  }
  const processMs = summarize(samples, 'processMs', threshold);
  const elapsed = summarize(samples, 'elapsedMs', threshold);
  return {
    name, command, args, n, inputBytes: input.length, inputSha256: sha256(input), outputSha256,
    processMs, elapsedMs: elapsed, regression: processMs.regression || elapsed.regression, samples,
  };
}
