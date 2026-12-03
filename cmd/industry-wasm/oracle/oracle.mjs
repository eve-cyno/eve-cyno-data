// Node oracle: loads the Go WASM module, feeds it the request lines in order, one at a time, writes the response lines.
// usage: node oracle.mjs <wasm_exec.js> <wasm> <requests> <out.ndjson> [benchN]
// BENCH and MEM lines go to stderr (console.error). Timings measure synchronous work (the Go js runtime runs the goroutine
// before the Promise constructor returns), plus a microtask hop for the await.
import { readFileSync, writeFileSync } from 'node:fs';
import vm from 'node:vm';

const [wasmExecPath, wasmPath, reqPath, outPath, benchArg] = process.argv.slice(2);
const benchN = Number(benchArg || 0);
vm.runInThisContext(readFileSync(wasmExecPath, 'utf8'), { filename: 'wasm_exec.js' });

const go = new Go();
const ready = new Promise((res) => { globalThis.industryReady = res; });
const { instance } = await WebAssembly.instantiate(readFileSync(wasmPath), go.importObject);
go.run(instance); // does not return until exit; keeps alive via select{}
await ready;

const ms = (t0) => Number(process.hrtime.bigint() - t0) / 1e6;
const pct = (sorted, p) => sorted[Math.max(1, Math.ceil(p / 100 * sorted.length)) - 1];
const reqId = (line) => { try { const id = JSON.parse(line).id; return id ? id : '?'; } catch { return '?'; } };

const lines = readFileSync(reqPath, 'utf8').split('\n');
const out = [];
for (const line of lines) {
  if (line === '') continue; // the native runner skips empty lines
  let t = process.hrtime.bigint();
  const resp = await industryHandle(line);
  const first = ms(t);
  out.push(resp);
  if (benchN > 0) {
    const runs = [];
    for (let i = 0; i < benchN; i++) { t = process.hrtime.bigint(); await industryHandle(line); runs.push(ms(t)); }
    runs.sort((a, b) => a - b);
    console.error(`BENCH ${reqId(line)} n=${benchN} first_ms=${first.toFixed(3)} median_ms=${pct(runs, 50).toFixed(3)} p95_ms=${pct(runs, 95).toFixed(3)} bytes=${Buffer.byteLength(resp)}`);
  }
}
writeFileSync(outPath, out.map((r) => r + '\n').join(''));
console.error(`MEM bytes=${instance.exports.mem.buffer.byteLength}`);
process.exit(0);
