/**
 * 生成 E2E 上传夹具 e2e-sample-photo.png(48×32 RGB 渐变,零第三方依赖)。
 * 用法:node e2e/fixtures/make-sample-png.mjs(重跑会覆盖同名 PNG,内容确定性一致)。
 */
import { deflateSync } from 'node:zlib';
import { writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const W = 48;
const H = 32;

// ---- CRC32(PNG 块校验用,查表法)----
const TABLE = new Int32Array(256);
for (let i = 0; i < 256; i += 1) {
  let c = i;
  for (let k = 0; k < 8; k += 1) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
  TABLE[i] = c;
}
function crc32(buf) {
  let c = 0xffffffff;
  for (const b of buf) c = TABLE[(c ^ b) & 0xff] ^ (c >>> 8);
  return (c ^ 0xffffffff) >>> 0;
}
function chunk(type, data) {
  const len = Buffer.alloc(4);
  len.writeUInt32BE(data.length);
  const body = Buffer.concat([Buffer.from(type, 'ascii'), data]);
  const crc = Buffer.alloc(4);
  crc.writeUInt32BE(crc32(body));
  return Buffer.concat([len, body, crc]);
}

// ---- 像素数据:水平+垂直渐变(scanline 前置 filter 字节 0)----
const raw = Buffer.alloc(H * (1 + W * 3));
let p = 0;
for (let y = 0; y < H; y += 1) {
  raw[p++] = 0;
  for (let x = 0; x < W; x += 1) {
    raw[p++] = Math.round((x * 255) / (W - 1)); // R 渐变
    raw[p++] = Math.round((y * 255) / (H - 1)); // G 渐变
    raw[p++] = 128; // B 恒定
  }
}

const ihdr = Buffer.alloc(13);
ihdr.writeUInt32BE(W, 0);
ihdr.writeUInt32BE(H, 4);
ihdr[8] = 8; // 位深 8
ihdr[9] = 2; // 色彩类型:真彩 RGB
ihdr[10] = 0; // 压缩
ihdr[11] = 0; // 过滤
ihdr[12] = 0; // 非隔行

const png = Buffer.concat([
  Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]), // PNG 签名
  chunk('IHDR', ihdr),
  chunk('IDAT', deflateSync(raw, { level: 9 })),
  chunk('IEND', Buffer.alloc(0)),
]);
const out = join(dirname(fileURLToPath(import.meta.url)), 'e2e-sample-photo.png');
writeFileSync(out, png);
console.log(`written: ${out} (${png.length} bytes)`);
