import { createInterface } from 'node:readline';

function run(job, n, seed) {
  let x = seed;
  switch (job) {
    case 0: return x;
    case 1:
      for (let i = n; i > 0; i--) x += i;
      return x;
    case 2:
      for (let i = n; i > 0; i--)
        x = (Math.imul(x ^ (x >>> 13), 1664525) + 1013904223) & 0x7fffffff;
      return x;
    case 3: {
      let total = 0;
      for (let i = 0; i < n; i++) {
        const v = ((seed + i) * 3 + 7) & 0x7fffffff;
        if ((v & 7) < 3) total += v;
      }
      return total;
    }
    case 4: {
      for (let i = n; i > 0; i--) x = (x + (i & 255)) * 0.9999997;
      const bits = new DataView(new ArrayBuffer(8));
      bits.setFloat64(0, x);
      return bits.getBigInt64(0);
    }
    case 5: {
      if (n & (n - 1)) throw Error('power of two required');
      const a = new Float64Array(n);
      for (let i = 0; i < n; i++) a[i] = ((seed + i) * 3 + 7) & 0x7fffffff;
      let total = 0;
      for (let i = n; i > 0; i--)
        total = ((total + a[(i * 17) & (n - 1)]) ^ i) & 0x7fffffff;
      return total;
    }
    default: throw Error('bad job');
  }
}

createInterface({input: process.stdin}).on('line', line => {
  const args = line.trim().split(' ').map(Number);
  if (args.length !== 3 || !args.every(Number.isInteger) ||
      args[1] < 1 || args[1] > 1e8 || args[2] < 0 || args[2] > 0x7fffffff)
    throw Error('bad input');
  process.stdout.write(String(run(...args)) + '\n');
});
