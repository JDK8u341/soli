import {spawnSync} from 'node:child_process';
import {readdirSync, readFileSync, writeFileSync} from 'node:fs';
import {cpus, release} from 'node:os';
import {join, resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
import {parseArgs} from 'node:util';
import {workloads} from './cases.mjs';
import {measure, sha256} from './measure.mjs';

const here = fileURLToPath(new URL('.', import.meta.url));
const root = resolve(here, '../..');
const script = task => 'wypn/cmd/' + task.command + '.soli';
const usage = 'node bench/runtime/run.mjs --baseline OLD --soli NEW ' +
  '[--quick] [--pairs N] [--warmup N] [--threshold PERCENT] [--case NAME] [--out FILE]';

// The entire library is small. Cover indirect imports without duplicating
// Soli's import resolver, and keep paths portable across checkouts.
function snapshot(binaries, tasks) {
  const hash = file => sha256(readFileSync(file));
  const sources = new Set(tasks.map(script));
  for (const file of readdirSync(join(root, 'wypn/lib')).sort()) {
    if (file.endsWith('.soli')) sources.add('wypn/lib/' + file);
  }
  return {
    baseline: hash(binaries.baseline), soli: hash(binaries.soli),
    schema: hash(join(here, 'schema.json')),
    sources: Object.fromEntries([...sources].map(file => [file, hash(join(root, file))])),
  };
}

function main() {
  const string = {type: 'string'}, flag = {type: 'boolean'};
  const {values: opt} = parseArgs({options: {
    baseline: string, soli: string, quick: flag, pairs: string, warmup: string,
    threshold: string, case: string, out: string, help: flag,
  }});
  if (opt.help) return console.log(usage);
  if (!opt.baseline || !opt.soli) throw Error(usage);

  const quick = Boolean(opt.quick);
  const pairs = Number(opt.pairs ?? (quick ? 4 : 8));
  const warmup = Number(opt.warmup ?? 1);
  const threshold = Number(opt.threshold ?? 10);
  if (!Number.isInteger(pairs) || pairs < 4 || pairs > 100 ||
      !Number.isInteger(warmup) || warmup < 0 || warmup > 10 ||
      !(threshold > 0 && Number.isFinite(threshold)))
    throw Error('Expected --pairs 4..100, --warmup 0..10, --threshold > 0');

  const tasks = workloads(quick).filter(t => opt.case === undefined || t.name === opt.case);
  if (!tasks.length) throw Error(`Unknown case ${opt.case}`);
  const binaries = {baseline: resolve(opt.baseline), soli: resolve(opt.soli)};
  const options = {quick, pairs, warmup, threshold};
  const report = {
    date: new Date().toISOString(), cpu: cpus()[0]?.model,
    os: [process.platform, release(), process.arch].join(' '), node: process.version,
    sha256: snapshot(binaries, tasks),
    options, tasks: [],
  };

  console.log('case          clock       old ms     new ms    paired   over  result');
  for (const task of tasks) {
    const source = join(root, script(task));
    const args = ['run', '--stats', source, '--', ...task.args];
    const result = measure(task, options, (build, input) => {
      const start = process.hrtime.bigint();
      const child = spawnSync(binaries[build], args, {
        cwd: here, windowsHide: true, input, timeout: 120_000, maxBuffer: 8 * 1024 * 1024,
      });
      const processMs = Number(process.hrtime.bigint() - start) / 1e6;
      if (child.error || child.status !== 0)
        throw Error(`${task.name} ${build} failed (${child.error ?? child.signal ?? child.status})\n${child.stderr ?? ''}`);
      return {processMs, stdout: child.stdout, stderr: child.stderr.toString()};
    });
    report.tasks.push({...result, script: script(task)});
    for (const metric of ['elapsedMs', 'processMs']) {
      const m = result[metric];
      console.log(task.name.padEnd(13), metric.padEnd(9), m.baseline.toFixed(3).padStart(10),
        m.soli.toFixed(3).padStart(10), (m.medianRatio.toFixed(3) + 'x').padStart(9),
        `${m.overThreshold}/${pairs}`.padStart(6), m.regression ? 'REGRESSION' : 'pass');
    }
  }
  if (JSON.stringify(report.sha256) !== JSON.stringify(snapshot(binaries, tasks)))
    throw Error('Binary, source or schema changed during measurement');
  report.regression = report.tasks.some(t => t.regression);
  if (opt.out) writeFileSync(opt.out, JSON.stringify(report, null, 2) + '\n');
  if (report.regression) process.exitCode = 1;
}

try {
  main();
} catch (error) {
  console.error(error.message);
  process.exitCode = 2;
}
