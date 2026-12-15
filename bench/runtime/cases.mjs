// Use the repository's real WYPN commands with deterministic inputs. Generate
// the expected bytes independently of both interpreters, before timing them.
const items = (n, fn) => Array.from({length: n}, (_, i) => fn(i));
const pad = (n, digits = 6) => String(n).padStart(digits, '0');

function frequency(n) {
  const hot = i => `hot_${pad(i, 2)}\n`;
  const half = (n - 50) / 2;
  const input = items(50, i => hot(i).repeat(150 - i)).join('') +
    items(half, i => `user_${pad(i)}\n`.repeat(4)).join('') +
    items(half, i => `k${i % 97}_tail_${pad(i)}\n`.repeat(3)).join('');
  const expected = items(10, i => `${150 - i}\t${hot(i)}`).join('');
  return {name: 'freqcount', command: '05-freqcount', args: ['--top', '10'], n, input, expected};
}

function sort(n) {
  // Match WYPN's xorshift64* sequence, including both unsigned wraps.
  let x = 0x9e3779b97f4a7c15n;
  const rows = items(n, i => {
    x ^= x >> 12n;
    x ^= BigInt.asUintN(64, x << 25n);
    x ^= x >> 27n;
    const v = BigInt.asUintN(64, x * 0x2545f4914f6cdd1dn);
    return {a: Number(v % 5000n), b: Number((v >> 16n) % 200n), i};
  });
  const line = ({a, b, i}) => `${a},tag_${pad(b, 3)},${i}\n`;
  const input = rows.map(line).join('');
  rows.sort((l, r) => l.a - r.a || r.b - l.b || l.i - r.i);
  return {name: 'multisort', command: '06-multisort', args: ['-t', ',', '-k', '1n', '-k', '2r'],
    n, input, expected: rows.map(line).join('')};
}

function canonical(n) {
  const input = '[' + items(n, i =>
    `{"z":${i},"a":"item_${pad(i)}","m":true,"b":[1,2.50,null]}`).join(',') + ']\n';
  const expected = JSON.stringify(items(n, i =>
    ({a: 'item_' + pad(i), b: [1, 2.5, null], m: true, z: i}))) + '\n';
  return {name: 'canonical', command: '11-jsoncodec', args: ['canonical'], n, input, expected};
}

function schema(n) {
  const input = JSON.stringify(items(n, id => {
    const record = {id, role: ['admin', 'user', 'guest'][id % 3], score: id % 101};
    if (record.role === 'admin') record.level = 2;
    return record;
  })) + '\n';
  return {name: 'schema', command: '15-json-schema', args: ['--schema', 'schema.json'],
    n, input, expected: '{"errors":[],"valid":true}\n'};
}

function xml(n) {
  const input = '<items xmlns="urn:stream">' + items(n, i =>
    `<item id="${pad(i)}" pad="0123456789abcdef0123456789abcdef"><name>n${pad(i)}</name></item>\n`
  ).join('') + '</items>\n';
  const command = '17-xml-stream';
  return [
    {name: 'xml-validate', command, args: ['validate'], n, input,
      expected: `elements=${2 * n + 1} max_depth=3 namespaces=1\n`},
    {name: 'xml-query', command, args: ['query-path', '--path', '/items/item/name'], n, input,
      expected: items(n, i => `n${pad(i)}\n`).join('')},
  ];
}

function grapheme(n) {
  // 20 clusters per line, including a combining mark, a ZWJ sequence and a flag.
  const line = 'abcdee\u0301中文世界👨\u200d👩\u200d👧\u200d👦🇺🇸fghijklm\n';
  return {name: 'grapheme', command: '18-grapheme-fmt', args: ['width'],
    n, input: line.repeat(n), expected: '26\t20\t28\t61\n'.repeat(n)};
}

export function workloads(quick) {
  const divisor = quick ? 5 : 1;
  return [
    frequency(10_000 / divisor),
    sort(15_000 / divisor),
    canonical(5_000 / divisor),
    schema(2_000 / divisor),
    ...xml(20_000 / divisor),
    grapheme(10_000 / divisor),
  ];
}
