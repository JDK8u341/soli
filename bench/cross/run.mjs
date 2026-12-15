import { spawn, spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { mkdtempSync, readFileSync, rmdirSync, unlinkSync, writeFileSync } from 'node:fs';
import { cpus, release, tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { createInterface } from 'node:readline';
import { fileURLToPath } from 'node:url';
import { parseArgs } from 'node:util';

const root = fileURLToPath(new URL('../../', import.meta.url));
const here = join(root, 'bench', 'cross');
const exe = process.platform === 'win32' ? '.exe' : '';
const string = { type: 'string' };
const { values: opt } = parseArgs({options: {
  runs: string, warmup: string, out: string, soli: string, baseline: string, quick: {type: 'boolean'},
  functional: {type: 'boolean'},
}});
const runs = Number(opt.runs ?? (opt.quick ? 3 : 5));
const warmup = Number(opt.warmup ?? 2);
if (!Number.isInteger(runs) || runs < 3 || runs > 31 || !(runs & 1) ||
    !Number.isInteger(warmup) || warmup < 1 || warmup > 10)
  throw Error('Expected odd --runs 3..31 and --warmup 1..10');

const tasks = [
  ['ipc', 1, 1],
  ['sum', 15_000_000, 120_000],
  ['mix', 10_000_000, 120_000],
  ['pipeline', 500_000, 20_000],
  ['damp', 2_000_000, 50_000],
  ['list', 131_072, 8192],
];
if (opt.functional) tasks.push(['nats', 4000, 400]);

// Independent oracles, outside both timing intervals. In particular, mix
// uses an exact-in-Number product and modulus instead of the worker's imul,
// while list reconstructs the permuted elements without storing an array.
function reference(job, n, seed) {
  let x = seed, sum = 0;
  switch (job) {
    case 0: return seed;
    case 1: return BigInt(seed) + BigInt(n) * BigInt(n + 1) / 2n;
    case 2:
      for (let i = 0; i < n; i++)
        x = ((x ^ Math.floor(x / 8192)) * 1664525 + 1013904223) % 2147483648;
      return x;
    case 3:
      for (let i = seed; i < seed + n; i++) {
        const y = (3 * i + 7) % 2147483648;
        if (y % 8 <= 2) sum += y;
      }
      return sum;
    case 4: {
      for (let i = n; i > 0; i--) x = (x + i % 256) * 0.9999997;
      const buf = Buffer.alloc(8);
      buf.writeDoubleLE(x);
      return buf.readBigInt64LE();
    }
    case 5:
      for (let i = n; i > 0; i--) {
        const y = ((seed + (17 * i) % n) * 3 + 7) % 2147483648;
        sum = ((sum + y) ^ i) & 0x7fffffff;
      }
      return sum;
    case 6:
      // Sixteen prefixes, each with its own starting point.
      return 16n * BigInt(n) * (BigInt(seed) + 7n) + 8n * BigInt(n) * BigInt(n);
    default: throw Error('bad job');
  }
}

const ms = start => Number(process.hrtime.bigint() - start) / 1e6;
const median = a => a.slice().sort((x, y) => x - y)[Math.floor(a.length / 2)];
const childOptions = {cwd: root, windowsHide: true};
const timeout = 120_000;

function command(file, args, input = '', env = process.env) {
  const r = spawnSync(file, args, {...childOptions, env, encoding:'utf8', input, timeout});
  if (r.error || r.status !== 0)
    throw Error([file, ...args, r.error ?? r.signal ?? r.status, r.stderr].join(' '));
  return r.stdout.trim();
}

function check(engine, sample, result) {
  if (sample.want !== result)
    throw Error(engine.name + ' returned ' + result + ' for ' + sample.input.trim() +
                ', expected ' + sample.want);
}

// Only one outstanding request. The interval starts before the stdin write
// and ends at the corresponding newline. Child startup and warmups precede
// the first recorded request. Diagnostics are emitted only after EOF.
function resident(engine, samples) {
  return new Promise((resolveResult, reject) => {
    const {file, args, name, sol} = engine;
    const child = spawn(file, sol ? ['run','--stats',...args.slice(1)] : args, childOptions);
    const lines = createInterface({input: child.stdout});
    const times = [];
    let start, timer, index = 0, stderr = '';
    function fail(error) {
      clearTimeout(timer);
      child.kill();
      reject(error);
    }
    function request() {
      clearTimeout(timer);
      timer = setTimeout(() => fail(Error(name + ' timeout at ' + index)), timeout);
      if (index === samples.length) return child.stdin.end();
      start = process.hrtime.bigint();
      child.stdin.write(samples[index].input);
    }
    child.on('error', fail);
    child.stdin.on('error', fail);
    child.stderr.on('data', chunk => {stderr += chunk});
    lines.on('line', line => {
      const elapsed = ms(start);
      try {
        if (index >= samples.length) throw Error(name + ' extra output');
        check(engine, samples[index], line);
        if (index >= warmup) times.push(elapsed);
        index++;
        request();
      } catch (e) { fail(e) }
    });
    child.on('close', code => {
      clearTimeout(timer);
      if (code !== 0 || times.length !== runs)
        return reject(Error(name + ' exit ' + code + ' at ' + index + ': ' + stderr));
      resolveResult({times, stats: stderr.trim()});
    });
    request();
  });
}

const hash = f => createHash('sha256').update(readFileSync(f)).digest('hex');
const temp = mkdtempSync(join(tmpdir(), 'soli-cross-'));
const created = [];
function binary(name) {
  const path = join(temp, name + exe);
  created.push(path);
  return path;
}

try {
  const go = binary('gobench'), clang = binary('clangbench'), loop = binary('loopbench');
  const soli = opt.soli ? resolve(opt.soli) : binary('soli');
  const source = join(here, 'kernels.soli');
  const flags = ['-std=c11','-O3','-ffp-contract=off'];
  command('go', ['build','-o',go,'./bench/cross/go']);
  command('clang', [...flags,'-o',clang,join(here,'clang','kernels.c')]);
  command('clang', [...flags,'-DKEEP_SUM_LOOP','-o',loop,join(here,'clang','kernels.c')]);
  if (!opt.soli) command('go',['build','-o',soli,'./cmd/soli']);
  command(soli,['check','--types',source]);

  const engines = [
    {name:'Soli', file:soli, args:['run',source],sol:true},
    {name:'Soli VM', file:soli, args:['run','--no-jit',source],sol:true},
    {name:'Go', file:go, args:[]},
    {name:'C', file:clang, args:[]},
    {name:'C loop', file:loop, args:[], sumOnly:true},
    {name:'Node', file:process.execPath, args:[join(here,'kernels.mjs')]},
  ];
  const functional = {};
  if (opt.functional) {
    const hs = binary('hsbench'), cl = binary('clbench');
    const ghc = process.env.GHC || 'ghc', sbcl = process.env.SBCL || 'sbcl';
    const ghcFlags = ['-O2','-Wall'];
    functional.ghc = command(ghc, ['--numeric-version']);
    functional.ghcFlags = ghcFlags;
    functional.sbcl = command(sbcl, ['--version']);
    created.push(join(temp,'Main.hi'),join(temp,'Main.o'));
    command(ghc,[...ghcFlags,'-outputdir',temp,'-o',hs,join(here,'Kernels.hs')]);
    // Save a compiled executable. Never reload the source during timing.
    command(sbcl,['--noinform','--no-sysinit','--no-userinit','--non-interactive',
      '--load',join(here,'kernels.lisp'),'--eval',
      "(sb-ext:save-lisp-and-die (sb-ext:posix-getenv \"SOLI_CL_OUTPUT\") :toplevel #'main :executable t)"],
      '', {...process.env,SOLI_CL_OUTPUT:cl});
    engines.push({name:'Haskell',file:hs,args:[],stream:true},
                 {name:'SBCL',file:cl,args:[],stream:true});
  }
  if (opt.baseline) engines.push({name:'Soli old',file:resolve(opt.baseline),args:['run',source],sol:true});

  const report = {
    date: new Date().toISOString(), runs, warmup, quick: !!opt.quick,
    cpu: cpus()[0]?.model, os: [process.platform,release(),process.arch].join(' '),
    go: command('go',['version']), clang: command('clang',['--version']).split(/\r?\n/)[0],
    cflags: flags, node: process.version, soli: command(soli,['version']),
    ...functional,
    sha256: Object.fromEntries(engines.map(e => [e.name,hash(e.file)])),
    tasks: [],
  };
  console.log('task         size      engine      resident ms   process ms');
  for (const [job,[name,normal,small]] of tasks.entries()) {
    const n = opt.quick ? small : normal;
    const samples = Array.from({length: runs+warmup}, (_,i) => {
      const seed = 123456789 + i*104729;
      return {input: [job,n,seed].join(' ')+'\n',want:String(reference(job,n,seed))};
    });
    const results = [];
    for (const engine of engines) {
      if (engine.sumOnly && name !== 'sum') continue;
      if (name === 'nats' && !engine.stream && !engine.sol) continue;
      const {times:residentMs,stats} = await resident(engine,samples);
      const processMs = [];
      for (const sample of samples.slice(warmup)) {
        const start = process.hrtime.bigint();
        const value = command(engine.file,engine.args,sample.input);
        processMs.push(ms(start));
        check(engine,sample,value);
      }
      const medianResidentMs = median(residentMs), medianProcessMs = median(processMs);
      results.push({engine:engine.name,medianResidentMs,medianProcessMs,residentMs,processMs,stats});
      console.log(name.padEnd(12),String(n).padEnd(9),engine.name.padEnd(10),
                  medianResidentMs.toFixed(3).padStart(11),medianProcessMs.toFixed(3).padStart(12));
    }
    report.tasks.push({name,n,samples,results});
  }
  if (opt.out) writeFileSync(opt.out,JSON.stringify(report,null,2)+'\n');
} finally {
  for (const f of created) {
    try {unlinkSync(f)} catch (e) {if (e.code !== 'ENOENT') throw e}
  }
  rmdirSync(temp);
}
