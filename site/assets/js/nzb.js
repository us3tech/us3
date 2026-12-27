// The NZB page: an NZB from a US3 token, computed in the browser and nowhere
// else. It must write byte for byte what pmpwrk nzb writes
// (internal/shared/nzb); site/nzb_test.go holds the two against each other.
const US3NZB = (() => {
  const B64 = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_';
  const B32 = 'abcdefghijklmnopqrstuvwxyz234567';
  const POSTER = 'us3 <us3@example.invalid>'; // pmpwrk nzb's default
  const TARGET_BLOCKS = 4096; // Spec §7.1
  const MAX_DATA_BLOCKS = 32768;
  // Sizes stay far below 2^53, so every product in the geometry is exact.
  const MAX_STREAM = 2 ** 50;

  const fail = (code) => { const e = new Error(code); e.code = code; throw e; };

  function encode(bytes, alphabet, width) {
    let s = '', acc = 0, bits = 0;
    for (const b of bytes) {
      acc = ((acc << 8) | b) & 0xffff;
      bits += 8;
      while (bits >= width) { bits -= width; s += alphabet[(acc >> bits) & ((1 << width) - 1)]; }
    }
    if (bits) s += alphabet[(acc << (width - bits)) & ((1 << width) - 1)];
    return s;
  }
  const b64url = (b) => encode(b, B64, 6);
  const b32 = (b) => encode(b, B32, 5);

  function b64urlDecode(s) {
    if (!/^[A-Za-z0-9_-]*$/.test(s)) return null;
    const out = [];
    let acc = 0, bits = 0;
    for (const c of s) {
      acc = ((acc << 6) | B64.indexOf(c)) & 0xffff;
      bits += 6;
      if (bits >= 8) { bits -= 8; out.push((acc >> bits) & 0xff); }
    }
    return Uint8Array.from(out);
  }

  const CRC = (() => {
    const t = new Uint32Array(256);
    for (let n = 0; n < 256; n++) {
      let c = n;
      for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
      t[n] = c >>> 0;
    }
    return t;
  })();
  function crc32(b) {
    let c = 0xffffffff;
    for (const x of b) c = CRC[(c ^ x) & 0xff] ^ (c >>> 8);
    return (c ^ 0xffffffff) >>> 0;
  }

  // Exact for operands below 2^53, which MAX_STREAM guarantees.
  function ceilDiv(a, b) {
    let q = Math.floor(a / b);
    while (q * b < a) q++;
    while (q > 0 && (q - 1) * b >= a) q--;
    return q;
  }

  // Spec §1.1, §1.2, §9.1 and §13.1, in the order token.ParseToken checks.
  function parseToken(s) {
    if (!s.startsWith('us3')) fail('prefix');
    const body = s.slice(3);
    const blob = b64urlDecode(body);
    if (!blob || body.length % 4 === 1) fail('base64');
    if (blob.length !== 55) fail('length');
    if (b64url(blob) !== body) fail('canonical');
    const dv = new DataView(blob.buffer);
    if (crc32(blob.subarray(0, 51)) !== dv.getUint32(51, true)) fail('crc');
    const t = {
      blob, version: blob[0], created: dv.getUint32(41, true),
      blockSize: dv.getUint16(45, true), recovery: blob[50], extension: '',
    };
    const size = dv.getBigUint64(33, true);
    if (t.version === 1) {
      t.extension = String.fromCharCode(blob[47], blob[48], blob[49]);
    } else if (t.version === 2) {
      if (blob[47] || blob[48] || blob[49]) fail('reserved');
    } else {
      fail('version');
    }
    if (t.blockSize < 128 || t.blockSize > 1000) fail('blocksize');
    if (t.recovery > 100) fail('recovery');
    if (t.version === 1 && !/^[a-z0-9]{3}$/.test(t.extension)) fail('extension');
    const stream = t.version === 1 ? size + 284n : size;
    if (stream === 0n || stream > BigInt(MAX_STREAM)) fail('size');
    t.streamSize = Number(stream);
    t.blockLen = t.blockSize * 1024;
    t.segments = ceilDiv(t.streamSize, t.blockLen);
    return t;
  }

  // Spec §11.1/§11.2: split at "&" after the first "?", first key wins, a
  // value that does not unescape is kept as written (nzblnk.ParseLink).
  function parseInput(raw) {
    const s = raw.trim();
    if (!/^nzblnk:/i.test(s)) return { token: s, title: '' };
    const q = {};
    const at = s.indexOf('?');
    if (at >= 0) {
      for (const pair of s.slice(at + 1).split('&')) {
        const eq = pair.indexOf('=');
        const k = unescape(eq < 0 ? pair : pair.slice(0, eq));
        const v = eq < 0 ? '' : unescape(pair.slice(eq + 1));
        if (!(k in q)) q[k] = v;
      }
    }
    if (!(q.h || '').startsWith('us3')) fail('foreign');
    return { token: q.h, title: q.t || '' };
  }
  function unescape(v) {
    try { return decodeURIComponent(v.replace(/\+/g, ' ')); } catch { return v; }
  }

  // The NZB file name: the last title level (Spec §11.3), with what Windows
  // refuses and every run of spaces replaced by "_".
  function fileName(title, fallback) {
    const levels = title.split('/').filter((l) => l && l !== '.' && l !== '..');
    const base = levels.length ? levels[levels.length - 1] : fallback;
    return base.replace(/[\u0000-\u001f\\:*?"<>|]/g, '_').replace(/\s+/g, '_') + '.nzb';
  }

  async function deriver(t) {
    const key = await crypto.subtle.importKey('raw', t.blob.slice(0, 51),
      { name: 'HMAC', hash: 'SHA-256' }, false, ['sign']);
    const enc = new TextEncoder();
    const h = async (ctx) => new Uint8Array(await crypto.subtle.sign('HMAC', key, ctx));
    // Spec §2.2 and §3: kind ‖ LE64(index) ‖ uint8(gen).
    const ids = async (kind, from, count) => {
      const k = enc.encode(kind);
      const jobs = [];
      for (let i = from; i < from + count; i++) {
        const c = new Uint8Array(k.length + 9);
        c.set(k);
        const dv = new DataView(c.buffer);
        dv.setUint32(k.length, i % 0x100000000, true);
        dv.setUint32(k.length + 4, Math.floor(i / 0x100000000), true);
        jobs.push(h(c).then((d) =>
          b32(d.subarray(0, 15)) + '@' + b32(d.subarray(15, 20)) + '.' + ['net', 'com', 'org'][d[20] % 3]));
      }
      return Promise.all(jobs);
    };
    return {
      password: async () => b64url(await h(enc.encode('us3/pass'))),
      articleName: async () => b32((await h(enc.encode('us3/name'))).subarray(0, 8)) + (t.version === 2 ? '.7z' : '.zip'),
      ids,
    };
  }

  // par2.NewGeometry and Geometry.PostedLayout (Spec §7.1, §7.3, §7.4).
  function par2Layout(t, name) {
    const m = Math.max(1, ceilDiv(t.streamSize, TARGET_BLOCKS * t.blockLen));
    const p2 = m * t.blockLen;
    const nBlocks = ceilDiv(t.streamSize, p2);
    if (nBlocks > MAX_DATA_BLOCKS) fail('par2limit');
    const parity = ceilDiv(t.recovery * nBlocks, 100);
    const indexLen = 360 + Math.ceil(name.length / 4) * 4 + 20 * nBlocks;
    const recvLen = 68 + p2;
    const two = (n) => String(n).padStart(2, '0');
    const out = [{ name: name + '.par2', size: indexLen }];
    for (let start = 0, count = 1; start < parity;) {
      if (start + count > parity) count = parity - start;
      out.push({ name: `${name}.vol${two(start)}+${two(count)}.par2`, size: indexLen + count * recvLen });
      start += count;
      count *= 2;
    }
    return out;
  }

  // encoding/xml's EscapeString.
  function esc(s) {
    let out = '';
    for (const ch of s) {
      const c = ch.codePointAt(0);
      if (ch === '"') out += '&#34;';
      else if (ch === "'") out += '&#39;';
      else if (ch === '&') out += '&amp;';
      else if (ch === '<') out += '&lt;';
      else if (ch === '>') out += '&gt;';
      else if (ch === '\t') out += '&#x9;';
      else if (ch === '\n') out += '&#xA;';
      else if (ch === '\r') out += '&#xD;';
      else if (c === 0x09 || c === 0x0a || c === 0x0d || (c >= 0x20 && c <= 0xd7ff) ||
        (c >= 0xe000 && c <= 0xfffd) || (c >= 0x10000 && c <= 0x10ffff)) out += ch;
      else out += '\uFFFD';
    }
    return out;
  }

  // nzb.Write: the stream under generation 0, then each PAR2 file as its
  // own entry (Spec §13.6, §13.7).
  async function build(t, { group, withPassword }) {
    if (!group) fail('group');
    const d = await deriver(t);
    const name = await d.articleName();
    const files = [{ name, size: t.streamSize, first: 0, kind: 'us3/seg' }];
    if (t.recovery > 0) {
      let j = 0;
      for (const pf of par2Layout(t, name)) {
        files.push({ name: pf.name, size: pf.size, first: j, kind: 'us3/par' });
        j += ceilDiv(pf.size, t.blockLen);
      }
    }
    const L = ['<?xml version="1.0" encoding="UTF-8"?>',
      '<!DOCTYPE nzb PUBLIC "-//newzBin//DTD NZB 1.1//EN" "http://www.newzbin.com/DTD/nzb/nzb-1.1.dtd">',
      '<nzb xmlns="http://www.newzbin.com/DTD/2003/nzb">'];
    // encoding/xml writes the empty head too.
    if (withPassword) {
      L.push('  <head>', `    <meta type="password">${esc(await d.password())}</meta>`, '  </head>');
    } else {
      L.push('  <head></head>');
    }
    for (const f of files) {
      const parts = ceilDiv(f.size, t.blockLen);
      const ids = await d.ids(f.kind, f.first, parts);
      L.push(`  <file poster="${esc(POSTER)}" date="${t.created}" subject="${esc(`${f.name} yEnc (1/${parts})`)}">`,
        '    <groups>', `      <group>${esc(group)}</group>`, '    </groups>', '    <segments>');
      for (let i = 0; i < parts; i++) {
        let n = t.blockLen;
        if (i === parts - 1 && f.size % t.blockLen !== 0) n = f.size % t.blockLen;
        L.push(`      <segment bytes="${n + Math.floor(n / 32) + 200}" number="${i + 1}">${ids[i]}</segment>`);
      }
      L.push('    </segments>', '  </file>');
    }
    L.push('</nzb>');
    return { xml: L.join('\n') + '\n', name, files: files.length };
  }

  return { parseInput, parseToken, fileName, build };
})();

if (typeof document !== 'undefined') {
  const tool = document.getElementById('nzb-tool');
  if (tool) {
    const $ = (id) => document.getElementById(id);
    const input = $('nzb-input'), group = $('nzb-group'), title = $('nzb-name'), pw = $('nzb-password');
    const out = $('nzb-result'), msg = (k) => tool.dataset['msg' + k[0].toUpperCase() + k.slice(1)] || tool.dataset.msgInvalid;
    const fmt = new Intl.NumberFormat(document.documentElement.lang, { maximumFractionDigits: 1 });
    const size = (n) => n >= 1e9 ? fmt.format(n / 1e9) + ' GB' : n >= 1e6 ? fmt.format(n / 1e6) + ' MB' : fmt.format(Math.ceil(n / 1e3)) + ' kB';
    let current = null, run = 0;

    const show = (state) => { for (const el of out.querySelectorAll('[data-state]')) el.hidden = el.dataset.state !== state; out.hidden = !state; };
    const render = async () => {
      const mine = ++run;
      current = null;
      if (!input.value.trim()) { show(''); return; }
      let link, t;
      try {
        link = US3NZB.parseInput(input.value);
        t = US3NZB.parseToken(link.token);
      } catch (e) {
        $('nzb-error').textContent = msg(e.code || 'invalid');
        show('error');
        return;
      }
      show('busy');
      let r;
      try {
        r = await US3NZB.build(t, { group: group.value.trim(), withPassword: pw.checked });
      } catch (e) {
        if (mine !== run) return;
        $('nzb-error').textContent = msg(e.code || 'invalid');
        show('error');
        return;
      }
      if (mine !== run) return;
      const name = US3NZB.fileName(title.value.trim() || link.title, r.name.replace(/\.[^.]+$/, ''));
      current = { xml: r.xml, name };
      $('nzb-file').textContent = name;
      $('nzb-version').textContent = tool.dataset.version + ' ' + t.version;
      $('nzb-kind').textContent = t.version === 2 ? tool.dataset.kindFolder : tool.dataset.kindFile + ' · .' + t.extension;
      $('nzb-size').textContent = size(t.streamSize);
      const par = r.xml.split('<segment ').length - 1 - t.segments;
      $('nzb-articles').textContent = tool.dataset.articles.replace('%s', t.segments).replace('%p', par);
      $('nzb-pw-note').hidden = !pw.checked;
      $('nzb-xml').textContent = r.xml;
      show('done');
    };
    for (const el of [input, group, title]) el.addEventListener('input', render);
    pw.addEventListener('change', render);
    $('nzb-save').addEventListener('click', () => {
      if (!current) return;
      const a = document.createElement('a');
      a.href = URL.createObjectURL(new Blob([current.xml], { type: 'application/x-nzb' }));
      a.download = current.name;
      a.click();
      setTimeout(() => URL.revokeObjectURL(a.href), 1000);
    });
    const copy = $('nzb-copy');
    copy.addEventListener('click', () => {
      if (!current) return;
      navigator.clipboard.writeText(current.xml).then(() => {
        const b = copy, label = b.textContent;
        b.textContent = b.dataset.done;
        setTimeout(() => { b.textContent = label; }, 1500);
      });
    });
    render();
  }
}
