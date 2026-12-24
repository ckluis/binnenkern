// This looks for a number that gives a form a hash with enough zeros in front.
// The hash is SHA-256. The one of the browser answers later each time, which
// takes far longer than the work itself.
const K = new Int32Array(64), H = new Int32Array(8);
for (let n = 2, i = 0; i < 64; n++) {
  let prime = true;
  for (let d = 2; d * d <= n; d++) if (n % d === 0) prime = false;
  if (!prime) continue;
  const part = x => (x - Math.floor(x)) * 4294967296 | 0;
  if (i < 8) H[i] = part(Math.sqrt(n));
  K[i++] = part(Math.cbrt(n));
}
const w = new Int32Array(64);
function firstWords(text) {
  // One block of 64 bytes is enough: the text of a form is short and plain.
  w.fill(0);
  for (let i = 0; i < text.length; i++) w[i >> 2] |= text.charCodeAt(i) << 24 - i % 4 * 8;
  w[text.length >> 2] |= 128 << 24 - text.length % 4 * 8;
  w[15] = text.length * 8;
  for (let i = 16; i < 64; i++) {
    const a = w[i - 15], b = w[i - 2];
    w[i] = w[i - 16] + w[i - 7] + ((a >>> 7 | a << 25) ^ (a >>> 18 | a << 14) ^ a >>> 3) + ((b >>> 17 | b << 15) ^ (b >>> 19 | b << 13) ^ b >>> 10) | 0;
  }
  let [a, b, c, d, e, f, g, h] = H;
  for (let i = 0; i < 64; i++) {
    const x = h + ((e >>> 6 | e << 26) ^ (e >>> 11 | e << 21) ^ (e >>> 25 | e << 7)) + (e & f ^ ~e & g) + K[i] + w[i] | 0;
    const y = ((a >>> 2 | a << 30) ^ (a >>> 13 | a << 19) ^ (a >>> 22 | a << 10)) + (a & b ^ a & c ^ b & c) | 0;
    h = g; g = f; f = e; e = d + x | 0; d = c; c = b; b = a; a = x + y | 0;
  }
  return a + H[0] | 0;
}
onmessage = e => {
  const [stamp, zeros] = e.data;
  for (let n = 0; ; n++) if (Math.clz32(firstWords(stamp + ":" + n)) >= zeros) return postMessage(String(n));
};
