// SPDX-License-Identifier: GPL-3.0-or-later
// Mock of Orbit Notes (docs/NOTES.md 3) for `npm run dev`: an in-memory vault with a few notes, a Tasks database
// and a shared file. Front matter handling is just enough for the demo (scalars and inline lists). Never built.
import type { IncomingMessage, ServerResponse } from 'node:http';
import { crc32, deflateSync, inflateRawSync } from 'node:zlib';
import { liveChecklists, parseChecklist } from '../src/lib/checklist.ts';
import { filterChips, filterText, groupRows, parseCond, valueOf } from '../src/lib/bases.ts';

type Item = { content?: string; bytes?: Buffer; mtime: number };
const now = Date.now();
const day = (n: number) => { const d = new Date(now + n * 86400000), two = (x: number) => String(x).padStart(2, '0'); return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}`; };
// png: a small RGB picture drawn by fn (the demo's screenshots and photos), so thumbnails show something.
export function png(w: number, h: number, fn: (x: number, y: number) => [number, number, number]): Buffer {
  const rawPx = Buffer.alloc((w * 3 + 1) * h);
  for (let y = 0; y < h; y++) for (let x = 0; x < w; x++) rawPx.set(fn(x / w, y / h), y * (w * 3 + 1) + 1 + x * 3);
  const chunk = (type: string, data: Buffer) => { const b = Buffer.alloc(12 + data.length); b.writeUInt32BE(data.length, 0); b.write(type, 4, 'latin1'); data.copy(b, 8); b.writeUInt32BE(crc32(b.subarray(4, 8 + data.length)) >>> 0, 8 + data.length); return b; };
  const head = Buffer.alloc(13); head.writeUInt32BE(w, 0); head.writeUInt32BE(h, 4); head.set([8, 2, 0, 0, 0], 8);
  return Buffer.concat([Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]), chunk('IHDR', head), chunk('IDAT', deflateSync(rawPx)), chunk('IEND', Buffer.alloc(0))]);
}
export const mix = (a: number[], b: number[], t: number): [number, number, number] => [0, 1, 2].map((i) => Math.round(a[i] + (b[i] - a[i]) * t)) as [number, number, number];
export const PNG = png(320, 200, (x, y) => (y > 0.16 && y < 0.2 && x > 0.08 && x < 0.5 ? [250, 250, 250] : y > 0.32 && y < 0.8 && x > 0.08 && x < 0.92 ? mix([28, 28, 32], [35, 35, 40], x) : mix([9, 9, 11], [16, 40, 32], (x + y) / 2)));
const BEACH = png(320, 240, (x, y) => (y < 0.55 ? mix([56, 132, 220], [190, 225, 250], y / 0.55) : y < 0.7 ? mix([20, 150, 170], [60, 190, 190], x) : mix([238, 214, 160], [214, 180, 120], y)));
const MAP = png(320, 240, (x, y) => ((Math.abs(x - y) < 0.02 || Math.abs(x + y - 1.1) < 0.015) ? [250, 250, 250] : (Math.floor(x * 6) + Math.floor(y * 5)) % 2 ? [205, 228, 200] : [226, 236, 215]));

// wav: a quiet tone (16 kHz mono), the demo meeting's recordings; pdf: a small real PDF of [n] pages of text.
export function wav(sec: number, hz: number): Buffer {
  const n = 16000 * sec, b = Buffer.alloc(44 + n * 2);
  b.write('RIFF', 0, 'latin1'); b.writeUInt32LE(36 + n * 2, 4); b.write('WAVEfmt ', 8, 'latin1'); b.writeUInt32LE(16, 16); b.writeUInt16LE(1, 20); b.writeUInt16LE(1, 22);
  b.writeUInt32LE(16000, 24); b.writeUInt32LE(32000, 28); b.writeUInt16LE(2, 32); b.writeUInt16LE(16, 34); b.write('data', 36, 'latin1'); b.writeUInt32LE(n * 2, 40);
  for (let i = 0; i < n; i++) b.writeInt16LE(Math.round(Math.sin((2 * Math.PI * hz * i) / 16000) * 900 * Math.min(1, (n - i) / 4000)), 44 + i * 2);
  return b;
}
function pdf(title: string, n: number): Buffer {
  const objs = ['<< /Type /Catalog /Pages 2 0 R >>', `<< /Type /Pages /Kids [${Array.from({ length: n }, (_, i) => `${3 + i * 2} 0 R`).join(' ')}] /Count ${n} >>`];
  for (let i = 0; i < n; i++) {
    const t = `BT /F1 26 Tf 64 760 Td (${title}) Tj ET BT /F1 13 Tf 64 728 Td (Page ${i + 1} of ${n}) Tj ET 0.06 0.6 0.45 rg 64 520 467 160 re f 0.3 g BT /F1 12 Tf 64 480 Td (Made up for the Notes demo.) Tj ET`;
    objs.push(`<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 ${3 + n * 2} 0 R >> >> /Contents ${4 + i * 2} 0 R >>`, `<< /Length ${t.length} >>\nstream\n${t}\nendstream`);
  }
  objs.push('<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>');
  let out = '%PDF-1.4\n';
  const offs = objs.map((o, i) => { const at = out.length; out += `${i + 1} 0 obj\n${o}\nendobj\n`; return at; });
  const x = out.length;
  out += `xref\n0 ${objs.length + 1}\n0000000000 65535 f \n${offs.map((o) => `${String(o).padStart(10, '0')} 00000 n \n`).join('')}trailer\n<< /Size ${objs.length + 1} /Root 1 0 R >>\nstartxref\n${x}\n%%EOF\n`;
  return Buffer.from(out, 'latin1');
}

// a long note, for the Book view: chapters of text, lists, code, a table and a picture
const PARA = 'The router sits in the hall, on the shelf above the meter, because that is the middle of the flat and the walls there are thin. It hands out addresses, keeps the guest network apart from ours, and restarts itself on the first Sunday of the month. When something is slow, look at the light on its front before anything else. ';
const LONG = '# Home network\n\n' + PARA + '\n\n' + ['Cabling', 'Wi-Fi', 'Addresses', 'Storage', 'Backups', 'When it breaks', 'Cameras', 'Guests'].map((t, i) => `## ${t}\n\n${PARA}${PARA}\n\n${i % 3 === 0 ? '| Room | Device | Address |\n|---|---|---|\n| Hall | Router | 192.168.1.1 |\n| Study | NAS | 192.168.1.20 |\n| Study | Printer | 192.168.1.31 |\n| Kitchen | Screen | 192.168.1.44 |\n\n' : i % 3 === 1 ? '```sh\n# who is on the network\nip neigh show | sort\nping -c 3 192.168.1.1\nssh admin@192.168.1.20 "df -h /volume1 && uptime"\nrsync -a --delete ~/Photos/ nas:/volume1/photos/\n```\n\n' : '![The shelf](Files/beach.png)\n\n'}### What to check\n\n- The cable from the wall is in port 1.\n- The switch under the desk has power.\n- [ ] Label the two spare cables\n- [x] Write down the admin name\n\n${PARA}See [[Ideas]] for what is next.\n\n> Nothing here is urgent. Make tea first.\n\n${PARA}\n`).join('\n');

function seed(): Map<string, Item> {
  const m = new Map<string, Item>();
  const put = (p: string, content: string, ago: number) => m.set(p, { content, mtime: now - ago * 60000 });
  put('Welcome.md', `# Welcome to Orbithread Notes\n\nYour notes live in a plain folder on this PC and stay in sync with your other PCs. Open the same folder in **Obsidian** and it just works.\n\n- [[Ideas]] — a scratchpad\n- [[Projects/Orbit launch|Orbit launch]] — a project page\n- Files you drop in **Shared files** reach every PC\n\n> [!tip] For AI agents\n> Claude Code and other agents can search, read and write these notes with Orbithread's MCP tools.\n\n#orbit #start\n`, 300);
  put('Guides/Home network.md', LONG, 300);
  // a book: units and chapters (docs/NOTES.md 10)
  put('House book/00 — Start here.md', '# The house book\n\nHow this house works, from the cellar up. Start with [[House book/01 — Water/01.1 — The main valve|the main valve]].\n', 900);
  [['01 — Water', ['01.0 Overview — Water', '01.1 — The main valve', '01.2 — The boiler', '01.10 — Winter']], ['02 — Power', ['02.1 — The fuse box', '02.2 — The meter']], ['10 — Garden', ['10.1 — The pump']]].forEach(([u, cs]) =>
    (cs as string[]).forEach((c, i) => put(`House book/${u}/${c}.md`, `# ${c}\n\n${PARA}\n\n## What it does\n\n${PARA}${PARA}\n\n- [ ] Look at it once a year\n- Keep the **red key** beside it\n\n${i % 2 ? `| Part | Where |\n|---|---|\n| Valve | Cellar |\n| Key | Hall |\n\n## When it breaks\n\n${PARA}${PARA}${PARA}\n\n> Make tea first.\n\n${PARA}` : PARA}\n`, 800)));
  put('Ideas.md', `---\ntags: [ideas]\n---\n# Ideas\n\n- [ ] Notes widget on the island\n- [x] Sync the vault between PCs\n- [ ] ==Daily review== routine for agents\n\nSee also [[Welcome]] and [[Not written yet]].\n`, 40);
  put('Projects/Orbit launch.md', `---\nstatus: doing\nowner: Alex\ndue: 2026-11-30\n---\n# Orbit launch\n\n| Step | Owner | Done |\n|---|---|:-:|\n| Landing page | Alex | ✓ |\n| Release notes | Claude | |\n\n\`\`\`bash\n./build.sh --release\n\`\`\`\n\n![[Files/screenshot.png]]\n`, 15);
  put('Inbox/2026-11-14.md', `- 09:12 call the bank about the card #todo\n- 11:40 Claude: build passed on teams-concept\n`, 5);
  put('Databases/Tasks/_database.json', JSON.stringify({ name: 'Tasks', description: 'Things to do, by status and due date', fields: [
    { name: 'status', type: 'select', options: ['todo', 'doing', 'done'] }, { name: 'due', type: 'date' }, { name: 'priority', type: 'number' },
    { name: 'labels', type: 'multi', options: ['orbit', 'notes', 'home'] }, { name: 'urgent', type: 'checkbox' }, { name: 'link', type: 'url' }] }, null, 2), 600);
  put('Databases/Tasks/Ship Notes.md', `---\nstatus: doing\ndue: 2026-11-20\npriority: 1\nlabels: [orbit, notes]\nurgent: true\nlink: https://github.com/orbit/notes\n---\nThe vault, sync and MCP tools.\n`, 20);
  put('Databases/Tasks/Write release notes.md', `---\nstatus: todo\ndue: 2026-11-25\npriority: 2\nlabels: [orbit]\n---\n`, 60);
  put('Databases/Tasks/Renew domain.md', `---\nstatus: done\npriority: 3\n---\n`, 2000);
  put('Projects/Board.md', `# Board\n\nThe open tasks, live:\n\n\`\`\`base\nfilters: 'file.inFolder("Databases/Tasks")'\nviews:\n  - type: table\n    name: Open\n\`\`\`\n\nThat's all.\n`, 10);
  m.set('Files/screenshot.png', { bytes: PNG, mtime: now - 90 * 60000 });
  m.set('Files/Trip/beach.png', { bytes: BEACH, mtime: now - 200 * 60000 });
  m.set('Files/Trip/map.png', { bytes: MAP, mtime: now - 210 * 60000 });
  m.set('Files/backup.zip', { bytes: Buffer.from('PK'), mtime: now - 5 * 86400000 });
  put('Projects/Reading.md', `---\ntags: [reading]\n---\n# Reading view\n\nA paragraph with **bold**, *italic*, ~~struck~~, ==highlight==, \`inline code\` and a [link](https://example.com). Long lines wrap at a comfortable measure so the eye finds the next line without effort.\n\n## Lists\n\n1. First\n2. Second\n   - nested bullet\n   - another\n3. Third\n\n- [ ] An open task\n- [x] A finished task\n\n## Callouts\n\n> [!note]\n> Plain note.\n\n> [!warning] Careful\n> This one warns.\n\n> [!danger] Stop\n> This one is red.\n\n> An ordinary quote, set apart from the text.\n\n### Code\n\n\`\`\`ts\nexport const answer = (n: number) => n * 42;\n\`\`\`\n\n---\n\n| Field | Type | Notes |\n|---|---|--:|\n| status | select | 3 |\n| due | date | 12 |\n`, 25);
  m.set('Files/Invoice 2026-10.pdf', { bytes: pdf('Invoice 2026-10', 2), mtime: now - 3 * 86400000 });
  m.set('Files/build.log', { bytes: Buffer.from(Array.from({ length: 60 }, (_, i) => `12:${String(i).padStart(2, '0')}:07 INFO  step ${i + 1}/60  ${i % 7 ? 'compile' : 'test'} ok (${(i * 37) % 900} ms)`).join('\n') + '\n12:59:59 DONE  build passed\n'), mtime: now - 50 * 60000 });
  // a recorded meeting (voice_notes.go): the note, and its folder with the transcript, both sides' sound, screenshots
  const mt = 'Meetings/2026-12-09 — Release planning', ml = '2026-12-09%20—%20Release%20planning/';
  put(`${mt}.md`, `---\nmeeting: 2026-12-09T10:00\ntags: [meeting, meeting-notes]\nsummary: Ship 5.0 on Thursday; notes on the phone first.\n---\n# Release planning\n\n## Decisions\n\n- Ship 5.0 on **Thursday**.\n- Files in notes open inside Orbithread.\n\n![The release board](${ml}shots/0001.jpg)\n\n## Recording\n\n- [Transcript](${ml}transcript.md)\n- [My microphone](${ml}audio-me.wav)\n- [The PC's sound](${ml}audio-them.wav)\n- Screenshots (1, in shots/): [00:42](${ml}shots/0001.jpg)\n`, 35);
  put(`${mt}/transcript.md`, `# Release planning: transcript\n\n**[00:00] Me:** Let's look at the board.\n\n**[00:42] Them:** Thursday works for us.\n`, 35);
  m.set(`${mt}/audio-me.wav`, { bytes: wav(6, 330), mtime: now - 35 * 60000 });
  m.set(`${mt}/audio-them.wav`, { bytes: wav(6, 247), mtime: now - 35 * 60000 });
  m.set(`${mt}/shots/0001.jpg`, { bytes: PNG, mtime: now - 35 * 60000 });
  // checklists from AI agents (docs/NOTES.md 8): one half done, one all done
  const iso = (ago: number) => new Date(now - ago * 60000).toISOString().replace(/\.\d+Z$/, 'Z');
  put('Checklists/Set up the new laptop.md', `---\ntype: checklist\nmade: ${iso(120)}\nby: Claude Code\nkeep: 7\n---\nDo these in order. The backup must finish before you sign out of the old one.\n\n` +
    `- [x] Back up the old laptop\n  Settings → Backup → Back up now. About 20 minutes.\n- [x] Sign in to the new laptop with your account\n- [x] Install Orbithread and pair it with your phone\n` +
    `- [ ] Copy the Documents folder\n  Use the USB drive, not the cloud: it is faster.\n- [ ] Install the printer driver\n- [ ] Turn on disk encryption\n- [ ] Sign out of the old laptop\n`, 110);
  put('Checklists/Ship 5.1.md', `---\ntype: checklist\nmade: ${iso(26 * 60)}\nby: Codex\nkeep: 3\n---\n- [x] Merge the release branch\n- [x] Build the installers\n- [x] Upload them\n  Windows, macOS and Linux.\n- [x] Post the release notes\n`, 60);
  // the CRM (docs/NOTES.md 11), not set up yet: a few records, and a meeting that names one. All made up.
  put('CRM/Companies/Harbour Coffee.md', `---\ntype: company\nwebsite: https://harbour.example.com\nphone: +1 555 0120\nlast_contact: ${day(-6)}\n---\n\nTwo coffee shops by the harbour.\n`, 400);
  put('CRM/People/Ada Brook.md', `---\ntype: person\ncompany: "[[Harbour Coffee]]"\nrole: Owner\nphone: +1 555 0101\nemail: ada@harbour.example.com\nlast_contact: ${day(-6)}\n---\n\nPrefers a call before ten.\n\n## Contact log\n\n- ${day(-6)} Agreed on the menu layout.\n- ${day(-24)} Sent the first draft.\n`, 390);
  put('CRM/People/Ben Castell.md', `---\ntype: person\ncompany: "[[Harbour Coffee]]"\nrole: Manager\nphone: +1 555 0102\nlast_contact: ${day(-48)}\n---\n`, 380);
  put('Notes/Priya Nair.md', `---\ntype: person\nrole: Accountant\nemail: priya@example.com\n---\n\nDoes the yearly accounts.\n`, 9000);
  for (const [n, stage, value, close] of [['Harbour website', 'proposal', 4800, 11], ['Loyalty cards', 'lead', 600, 40], ['Menu boards', 'won', 950, -20], ['Second shop', 'talking', '', 70]] as const)
    put(`CRM/Deals/${n}.md`, `---\ntype: deal\ncompany: "[[Harbour Coffee]]"\nperson: "[[Ada Brook]]"\nstage: ${stage}\n${value ? `value: ${value}\n` : ''}close: ${day(close)}\n---\n`, 370);
  put('CRM/Projects/Harbour site build.md', `---\ntype: project\ncompany: "[[Harbour Coffee]]"\ndeal: "[[Harbour website]]"\nstatus: active\ndue: ${day(30)}\n---\n`, 360);
  for (const [n, about, due] of [['Send the poster sizes', 'Ben Castell', day(-2)], ['Call Ada about the menu', 'Ada Brook', `${day(0)}T09:30`], ['Write the proposal', 'Second shop', day(3)], ['Ask for the photos', 'Harbour site build', day(21)], ['Find a printer', '', '']])
    put(`CRM/Follow-ups/${n}.md`, `---\ntype: follow-up\n${about ? `about: "[[${about}]]"\n` : ''}${due ? `due: ${due}\n` : ''}status: open\n---\n`, 350);
  put('Meetings/Harbour menu review.md', `---\ntype: meeting\ndate: ${day(-6)}T10:00\nwith: [Ada Brook, Ben Castell]\n---\n# Harbour menu review\n\n- The menu gets its own page.\n`, 340);
  return m;
}

const cleanRel = (p: string) => p.replace(/\\/g, '/').split('/').map((x) => x.trim()).filter((x) => x && x !== '.' && x !== '..').join('/');

// unzip: the entries of a .zip from its central directory (stored and deflated entries; anything else: data null).
function unzip(buf: Buffer): { name: string; data: Buffer | null }[] {
  let e = buf.length - 22;
  while (e >= 0 && buf.readUInt32LE(e) !== 0x06054b50) e--;
  if (e < 0) throw new Error('not a zip');
  const n = buf.readUInt16LE(e + 10);
  let o = buf.readUInt32LE(e + 16);
  const out: { name: string; data: Buffer | null }[] = [];
  for (let i = 0; i < n && buf.readUInt32LE(o) === 0x02014b50; i++) {
    const method = buf.readUInt16LE(o + 10), csize = buf.readUInt32LE(o + 20), nl = buf.readUInt16LE(o + 28), xl = buf.readUInt16LE(o + 30), cl = buf.readUInt16LE(o + 32), lo = buf.readUInt32LE(o + 42);
    const name = buf.subarray(o + 46, o + 46 + nl).toString('utf8');
    const start = lo + 30 + buf.readUInt16LE(lo + 26) + buf.readUInt16LE(lo + 28), body = buf.subarray(start, start + csize);
    let data: Buffer | null = null;
    try { data = method === 0 ? Buffer.from(body) : method === 8 ? inflateRawSync(body) : null; } catch { data = null; }
    out.push({ name, data });
    o += 46 + nl + xl + cl;
  }
  return out;
}

// what /crm/setup adds (docs/NOTES.md 11)
const CRM: { type: string; folder: string; fields: { name: string; type: string; options?: string[]; default?: string }[] }[] = [
  { type: 'person', folder: 'CRM/People', fields: [...['company', 'role', 'phone', 'email'].map((name) => ({ name, type: 'text' })), { name: 'last_contact', type: 'date' }] },
  { type: 'company', folder: 'CRM/Companies', fields: [{ name: 'website', type: 'url' }, { name: 'phone', type: 'text' }, { name: 'email', type: 'text' }, { name: 'last_contact', type: 'date' }] },
  { type: 'deal', folder: 'CRM/Deals', fields: [{ name: 'company', type: 'text' }, { name: 'person', type: 'text' }, { name: 'stage', type: 'select', options: ['lead', 'talking', 'proposal', 'won', 'lost'], default: 'lead' }, { name: 'value', type: 'number' }, { name: 'close', type: 'date' }, { name: 'last_contact', type: 'date' }] },
  { type: 'project', folder: 'CRM/Projects', fields: [{ name: 'company', type: 'text' }, { name: 'person', type: 'text' }, { name: 'deal', type: 'text' }, { name: 'status', type: 'select', options: ['planned', 'active', 'paused', 'done'], default: 'planned' }, { name: 'due', type: 'date' }] },
  { type: 'follow-up', folder: 'CRM/Follow-ups', fields: [{ name: 'about', type: 'text' }, { name: 'due', type: 'date' }, { name: 'status', type: 'select', options: ['open', 'done'], default: 'open' }] },
];

const parent = (p: string) => (p.includes('/') ? p.slice(0, p.lastIndexOf('/')) : '');
const base = (p: string) => p.slice(p.lastIndexOf('/') + 1);

function fm(content: string): { props: Record<string, unknown>; order: string[]; body: string } {
  const m = /^---\n([\s\S]*?)\n---\n?/.exec(content);
  if (!m) return { props: {}, order: [], body: content };
  const props: Record<string, unknown> = {}, order: string[] = [];
  for (const l of m[1].split('\n')) {
    const i = l.indexOf(':');
    if (i < 1) continue;
    const k = l.slice(0, i).trim(), v = l.slice(i + 1).trim();
    order.push(k);
    props[k] = /^".*"$/.test(v) ? JSON.parse(v) : v.startsWith('[') ? v.slice(1, -1).split(',').map((x) => x.trim().replace(/^"(.*)"$/, '$1')).filter(Boolean)
      : v === 'true' || v === 'false' ? v === 'true' : v !== '' && !isNaN(Number(v)) ? Number(v) : v || null;
  }
  return { props, order, body: content.slice(m[0].length) };
}
function render(props: Record<string, unknown>, order: string[], body: string): string {
  const keys = [...order.filter((k) => k in props), ...Object.keys(props).filter((k) => !order.includes(k))];
  if (!keys.length) return body;
  return `---\n${keys.map((k) => { const v = props[k], q = (x: unknown) => (typeof x === 'string' && /^\[|^[+\d]\d*$|: /.test(x) ? JSON.stringify(x) : x); return `${k}: ${Array.isArray(v) ? `[${v.map(q).join(', ')}]` : q(v) ?? ''}`; }).join('\n')}\n---\n${body}`;
}
const titleOf = (p: string, c: string) => (fm(c).props.title as string) || /^#\s+(.+)$/m.exec(fm(c).body)?.[1]?.trim() || base(p).replace(/\.md$/, '');
const tagsOf = (c: string) => {
  const { props, body } = fm(c);
  const t = new Set<string>(Array.isArray(props.tags) ? (props.tags as string[]) : []);
  for (const m of body.matchAll(/(?:^|\s)#([\p{L}\p{N}_/-]+)/gu)) if (!/^\d+$/.test(m[1])) t.add(m[1]);
  return [...t];
};
const linksOf = (c: string) => [...new Set([...`${JSON.stringify(fm(c).props)}\n${fm(c).body}`.matchAll(/!?\[\[([^\]|#]+)/g)].map((m) => m[1].trim()))];

export function vaultMock(publish: (type: string, data?: unknown) => void) {
  const v = seed();
  // bases (docs/NOTES.md 9): kept as JSON here (the agent writes YAML); queries understand file.inFolder and simple
  // `prop op value` filters, sort by the first rule, and group — just enough for the demo
  const bmap = new Map<string, { base: any; mtime: number }>([['Databases/Tasks/Tasks.base', { mtime: now - 30 * 60000, base: {
    filters: { and: ['file.inFolder("Databases/Tasks")'] }, formulas: { late: 'due < today() && status != "done"' }, properties: { status: { displayName: 'Status' } },
    views: [
      { type: 'table', name: 'All', order: ['file.name', 'status', 'due', 'priority', 'labels', 'urgent'], sort: [{ property: 'due', direction: 'ASC' }] },
      { type: 'board', name: 'Board', order: ['file.name', 'due', 'labels'], groupBy: { property: 'status', direction: 'ASC' } },
      { type: 'calendar', name: 'Calendar', date: 'due', order: ['file.name'] },
      { type: 'cards', name: 'Cards', order: ['file.name', 'status', 'due'], image: 'cover' },
    ] } }]]);
  let sync = true, dir = '', checklistDays = 7, marks: any[] = [];
  const hash = (p: string) => `${p.length}-${v.get(p)?.mtime}`;
  const changed = () => publish('vault', {});
  const find = (p: string) => [...v.keys()].find((k) => k.toLowerCase() === p.toLowerCase());
  const resolve = (t: string) => find(t) || find(`${t}.md`) || [...v.keys()].find((k) => base(k).toLowerCase() === `${t}.md`.toLowerCase() || base(k).toLowerCase() === t.toLowerCase()) || '';
  const folders = () => { const s = new Set<string>(['Inbox', 'Files']); for (const k of v.keys()) for (let d = parent(k); d; d = parent(d)) s.add(d); return s; };
  const note = (p: string) => {
    const it = v.get(p)!, c = it.content!, f = fm(c);
    const backlinks = [...v.entries()].filter(([k, x]) => k !== p && x.content && linksOf(x.content).some((l) => resolve(l) === p)).map(([k, x]) => ({ path: k, title: titleOf(k, x.content!) }));
    // [text](relative/path): next to the note first, as the agent resolves it (vault.go resolve)
    const rel = [...f.body.matchAll(/\]\(([^)\s:]+)\)/g)].map((m) => { const t = decodeURIComponent(m[1]); return { target: t, path: find(cleanRel(`${parent(p)}/${t}`)) || resolve(t) || undefined }; });
    return { path: p, title: titleOf(p, c), content: c, props: f.props, propOrder: f.order, tags: tagsOf(c), links: [...new Map([...linksOf(c).map((t) => ({ target: t, path: resolve(t) || undefined })), ...rel].map((l) => [l.target, l])).values()],
      backlinks, hash: hash(p), size: c.length, mtime: it.mtime };
  };
  const checklist = (c: string) => parseChecklist(c, fm(c).props)?.info;
  const entry = (p: string) => { const it = v.get(p)!; return it.content !== undefined && p.endsWith('.md') ? { path: p, kind: 'note', size: it.content.length, mtime: it.mtime, title: titleOf(p, it.content), tags: tagsOf(it.content), checklist: checklist(it.content) } : { path: p, kind: 'file', size: it.bytes?.length ?? it.content?.length ?? 0, mtime: it.mtime }; };
  const hit = (p: string, q = '') => { const e = entry(p) as any; const body = v.get(p)!.content && e.kind === 'note' ? fm(v.get(p)!.content!).body.replace(/```[\s\S]*?```/g, ' ').replace(/^#\s.*$/m, ' ').replace(/!?\[\[([^\]|]*\|)?([^\]]*)\]\]/g, '$2').replace(/[#>*_`~=|]+|^\s*[-:]+\s*$/gm, ' ').replace(/\s+/g, ' ').trim() : ''; const i = q ? body.toLowerCase().indexOf(q.toLowerCase()) : 0; return { path: p, kind: e.kind, title: e.title || base(p), score: 1, snippet: body.slice(Math.max(0, i - 40), Math.max(0, i - 40) + 160), tags: e.tags, mtime: e.mtime }; };
  const dbs = () => [...v.keys()].filter((k) => base(k) === '_database.json').map((k) => {
    const s = JSON.parse(v.get(k)!.content!), d = parent(k);
    return { path: d, ...s, rows: [...v.keys()].filter((x) => parent(x) === d && x.endsWith('.md') && !base(x).startsWith('_')).length };
  });
  const rows = (d?: string) => [...v.keys()].filter((x) => (d === undefined || parent(x) === d) && x.endsWith('.md') && !base(x).startsWith('_')).map((p) => ({ path: p, title: titleOf(p, v.get(p)!.content!), props: fm(v.get(p)!.content!).props, mtime: v.get(p)!.mtime, hash: hash(p) }));
  const write = (p: string, content: string) => { v.set(p, { content, mtime: Date.now() }); changed(); };
  const free = (p: string) => { let q = p; for (let i = 2; find(q); i++) q = p.replace(/(\.[^./]+)?$/, ` ${i}$1`); return q; };
  // put2: uploaded bytes; text-like files are kept as text so notes read back
  const put2 = (p: string, data: Buffer) => { v.set(p, /\.(md|txt|json|csv)$/i.test(p) ? { content: data.toString('utf8'), mtime: Date.now() } : { bytes: data, mtime: Date.now() }); };

  function json(res: ServerResponse, code: number, x: unknown) { res.statusCode = code; res.setHeader('Content-Type', 'application/json'); res.end(JSON.stringify(x)); }
  const raw = (req: IncomingMessage) => new Promise<Buffer>((ok) => { const c: Buffer[] = []; req.on('data', (d) => c.push(d)); req.on('end', () => ok(Buffer.concat(c))); });

  // handle: true when it answered. b = the parsed JSON body (unused for uploads, which read req themselves).
  // store: the items themselves, for the Meetings mock (mock/meetings.ts), which reads and deletes a meeting's files
  return Object.assign(async function handle(p: string, m: string, url: URL, b: any, req: IncomingMessage, res: ServerResponse): Promise<boolean> {
    if (!p.startsWith('/api/vault')) return false;
    const path = url.searchParams.get('path') || '';
    const r = p.slice('/api/vault'.length);
    if (r === '' && m === 'GET') {
      const notes = [...v.keys()].filter((k) => k.endsWith('.md')).length;
      return json(res, 200, { root: dir || 'C:\\Users\\you\\Documents\\Orbit Vault', id: 'mockvault', notes, files: v.size - notes, folders: folders().size, bytes: 12345,
        sync: { on: sync, peers: sync ? [{ id: 'pc2', name: 'Laptop', lastSync: new Date(Date.now() - 40000).toISOString() }, { id: 'pc3', name: 'Studio Mac', lastSync: new Date(Date.now() - 200000).toISOString() }] : [] } }), true;
    }
    if (r === '/checklists') return json(res, 200, { checklists: liveChecklists([...v.keys()].filter((k) => k.endsWith('.md')).map(entry) as { checklist?: ReturnType<typeof checklist> }[]) }), true;
    if (r === '/tree') return json(res, 200, { entries: [...[...folders()].map((f) => ({ path: f, kind: 'folder' })), ...[...v.keys()].map(entry), ...[...bmap].map(([k, x]) => ({ path: k, kind: 'file', size: 300, mtime: x.mtime }))] }), true;
    if (r === '/crm/setup') { // as the agent: only what isn't there yet
      const created: string[] = [], kept: string[] = [];
      for (const k of CRM) {
        const schema = `${k.folder}/_database.json`, bp = `${k.folder}/${base(k.folder)}.base`;
        if (find(schema)) kept.push(schema); else { v.set(schema, { content: JSON.stringify({ name: base(k.folder), fields: [{ name: 'type', type: 'select', options: [k.type], default: k.type }, ...k.fields] }, null, 2), mtime: Date.now() }); created.push(schema); }
        if (bmap.has(bp)) kept.push(bp); else {
          const g = k.fields.find((f) => f.type === 'select')?.name, order = ['file.name', ...k.fields.map((f) => f.name)];
          bmap.set(bp, { mtime: Date.now(), base: { filters: { and: [`type == "${k.type}"`] }, views: [{ type: 'table', name: base(k.folder), order }, ...(g && k.type !== 'follow-up' ? [{ type: 'kanban', name: 'Board', order, groupBy: { property: g, direction: 'ASC' } }] : [])] } });
          created.push(bp);
        }
      }
      changed();
      return json(res, 200, { created, kept }), true;
    }
    if (r === '/base/query' && b.base && typeof b.base === 'object') { // the CRM's questions: a list of or-ed type / with / link conditions
      const or: string[] = b.base.filters?.or || [];
      const all = rows().filter((x) => or.some((c) => { const t = /^type == "(.+)"$/.exec(c), l = /^file\.hasLink\("(.+)"\)$/.exec(c); return t ? String(x.props.type ?? '').toLowerCase() === t[1] : l ? linksOf(v.get(x.path)!.content!).some((y) => resolve(y) === l[1]) : 'with' in x.props; }));
      return json(res, 200, { view: { name: 'all', type: 'table', index: 0 }, views: [], columns: [], rows: all.map((x) => ({ ...x, values: { 'file.links': linksOf(v.get(x.path)!.content!) } })), total: all.length }), true;
    }
    if (r.startsWith('/base')) {
      const bname = (k: string) => base(k).replace(/\.base$/i, '');
      const bfile = (k: string) => ({ path: k, name: bname(k), hash: `b${bmap.get(k)!.mtime}`, base: bmap.get(k)!.base });
      if (r === '/bases') return json(res, 200, { bases: [...bmap].map(([k, x]) => ({ path: k, name: bname(k), views: (x.base.views || []).map((w: any) => ({ name: w.name, type: w.type })) })) }), true;
      if (r === '/base' && m === 'GET') return bmap.has(path) ? json(res, 200, bfile(path)) : json(res, 404, { error: 'not found' }), true;
      if (r === '/base' && m === 'PUT') {
        if (b.ifHash && bmap.has(path) && b.ifHash !== `b${bmap.get(path)!.mtime}`) return json(res, 409, { error: 'changed since it was read' }), true;
        bmap.set(path, { base: b.base, mtime: Date.now() }); changed(); return json(res, 200, bfile(path)), true;
      }
      if (r === '/base/from-db') {
        const k = `${path}/${base(path)}.base`;
        if (bmap.has(k)) return json(res, 409, { error: `${k} already exists` }), true;
        const d = dbs().find((x) => x.path === path), f = d?.fields || [];
        const views: any[] = [{ type: 'table', name: 'Table', order: ['file.name', ...f.map((x: any) => x.name)] }];
        const sel = f.find((x: any) => x.type === 'select'), date = f.find((x: any) => x.type === 'date');
        if (sel) views.push({ type: 'board', name: 'Board', order: ['file.name'], groupBy: { property: sel.name, direction: 'ASC' } });
        if (date) views.push({ type: 'calendar', name: 'Calendar', order: ['file.name'], date: date.name });
        bmap.set(k, { mtime: Date.now(), base: { filters: { and: [`file.inFolder("${path}")`] }, views } }); changed();
        return json(res, 200, { path: k }), true;
      }
      const bq = b.path ? bmap.get(b.path)?.base : typeof b.base === 'string' ? { filters: /inFolder\("([^"]+)"\)/.exec(b.base) ? { and: [`file.inFolder("${/inFolder\("([^"]+)"\)/.exec(b.base)![1]}")`] } : undefined, views: [{ type: /type:\s*(\w+)/.exec(b.base)?.[1] || 'table', name: 'Embedded' }] } : null;
      if (!bq) return json(res, 404, { error: 'not found' }), true;
      const vi = typeof b.view === 'number' && b.view < (bq.views || []).length ? b.view : 0, vw = (bq.views || [])[vi] || { type: 'table', name: 'Table' };
      const folder = /inFolder\("([^"]+)"\)/.exec(filterText(bq.filters))?.[1] || parent(b.path || '');
      if (r === '/base/row') {
        let p2 = `${folder}/${String(b.title).replace(/[\\/:*?"<>|]/g, ' ')}.md`; for (let i = 2; find(p2); i++) p2 = `${folder}/${b.title} ${i}.md`;
        write(p2, render(b.props || {}, [], '')); return json(res, 200, note(p2)), true;
      }
      const fields: any[] = dbs().find((x) => x.path === folder)?.fields || [];
      const today = new Date().toISOString().slice(0, 10);
      let rs = rows(folder).map((x) => ({ ...x, values: { 'file.name': x.title, 'formula.late': !!x.props.due && String(x.props.due) < today && x.props.status !== 'done', ...x.props } as Record<string, unknown> }));
      for (const c of filterChips(vw.filters).chips) {
        const k = c.cond; if (!k) continue;
        const key = k.prop.replace(/^note\./, '');
        rs = rs.filter((x) => { const y = x.props[key]; return k.op === '==' ? y === k.value : k.op === '!=' ? y !== k.value : k.op === 'contains' ? JSON.stringify(y ?? '').includes(String(k.value)) : k.op === '>' ? (y as any) > (k.value as any) : k.op === '<' ? (y as any) < (k.value as any) : true; });
      }
      if (b.text) rs = rs.filter((x) => `${x.title} ${JSON.stringify(x.props)}`.toLowerCase().includes(String(b.text).toLowerCase()));
      const s0 = vw.sort?.[0];
      if (s0) { const d = String(s0.direction).toUpperCase() === 'DESC' ? -1 : 1; rs.sort((a, x) => { const p1 = valueOf(a, s0.property), p2 = valueOf(x, s0.property); return p1 == null ? 1 : p2 == null ? -1 : String(p1).localeCompare(String(p2), undefined, { numeric: true }) * d; }); }
      const order: string[] = vw.order?.length ? vw.order : ['file.name', ...fields.map((f) => f.name)];
      const columns = order.map((id) => { const f = fields.find((x) => x.name === id.replace(/^note\./, '')); return { id, name: id === 'file.name' ? 'Name' : bq.properties?.[id]?.displayName || id.replace(/^(note|formula)\./, ''), type: f?.type || (id === 'formula.late' ? 'checkbox' : 'text'), options: f?.options, editable: !/^(file|formula)\./.test(id) }; });
      const g = vw.groupBy?.property;
      const groups = g ? groupRows(rs.map((_, i) => i), (i) => valueOf(rs[i], g), [], false).map((x) => ({ key: x.key, rows: x.rows })) : undefined;
      return json(res, 200, { view: { name: vw.name, type: vw.type, index: vi, date: vw.date, image: vw.image }, views: (bq.views || []).map((w: any) => ({ name: w.name, type: w.type })), columns, groupBy: g, groups, rows: rs, total: rs.length, errors: [] }), true;
    }
    if (r === '/note' && m === 'GET') { const k = find(path); return k ? json(res, 200, note(k)) : json(res, 404, { error: 'not found' }), true; }
    if (r === '/note' && m === 'PUT') {
      const k = find(path);
      if (b.ifHash === 'new' && k) return json(res, 409, { error: `${path} already exists` }), true;
      if (b.ifHash && b.ifHash !== 'new' && (!k || hash(k) !== b.ifHash)) return json(res, 409, { error: 'changed since it was read' }), true;
      write(k || path, String(b.content ?? ''));
      return json(res, 200, note(k || path)), true;
    }
    if (r === '/append') { const k = find(path) || path; const c = v.get(k)?.content || ''; write(k, `${c}${c && !c.endsWith('\n') ? '\n' : ''}${b.text}\n`); return json(res, 200, note(k)), true; }
    if (r === '/props') {
      const k = find(path); if (!k) return json(res, 404, { error: 'not found' }), true;
      if (b.ifHash && hash(k) !== b.ifHash) return json(res, 409, { error: 'changed since it was read' }), true;
      const f = fm(v.get(k)!.content!);
      for (const [x, y] of Object.entries(b.props || {})) { if (y === null) delete f.props[x]; else f.props[x] = y; }
      write(k, render(f.props, f.order, typeof b.body === 'string' ? `${b.body}\n` : f.body));
      return json(res, 200, note(k)), true;
    }
    if (r === '/folder') { v.set(`${path}/.keep`, { content: '', mtime: Date.now() }); v.delete(`${path}/.keep`); folders(); changed(); return json(res, 200, { ok: true }), true; }
    if (r === '/move') {
      const from = find(b.from); if (!from) { const kids = [...v.keys()].filter((k) => k.startsWith(`${b.from}/`)); for (const k of kids) { v.set(b.to + k.slice(b.from.length), v.get(k)!); v.delete(k); } changed(); return json(res, 200, { ok: true }), true; }
      v.set(b.to, { ...v.get(from)!, mtime: Date.now() }); v.delete(from); changed(); return json(res, 200, { ok: true }), true;
    }
    if (r === '/entry' && m === 'DELETE') { for (const k of [...v.keys()]) if (k === path || k.startsWith(`${path}/`)) v.delete(k); changed(); return json(res, 200, { ok: true }), true; }
    if (r === '/search') {
      const q = (url.searchParams.get('q') || '').trim();
      const tag = /^#(\S+)$/.exec(q)?.[1] || /^tag:(\S+)$/.exec(q)?.[1];
      const ks = [...v.keys()].filter((k) => base(k) !== '_database.json' && (tag ? (v.get(k)!.content && tagsOf(v.get(k)!.content!).some((t) => t.toLowerCase().startsWith(tag.toLowerCase())))
        : q.toLowerCase().replace(/"/g, '').split(/\s+/).filter(Boolean).every((wd) => `${k}\n${v.get(k)!.content || ''}`.toLowerCase().includes(wd))));
      return json(res, 200, { hits: ks.map((k) => hit(k, tag ? '' : q.replace(/"/g, '').split(/\s+/)[0] || '')).sort((a, x) => x.mtime - a.mtime) }), true;
    }
    if (r === '/tags') { const c = new Map<string, number>(); for (const it of v.values()) if (it.content) for (const t of tagsOf(it.content)) c.set(t, (c.get(t) || 0) + 1); return json(res, 200, { tags: [...c].map(([tag, count]) => ({ tag, count })).sort((a, x) => x.count - a.count) }), true; }
    if (r === '/reveal') return json(res, b.path ? 200 : 400, b.path ? { ok: true } : { error: 'which note?' }), true;
    if (r === '/recent') return json(res, 200, { hits: [...v.keys()].filter((k) => k.endsWith('.md')).map((k) => hit(k)).sort((a, x) => x.mtime - a.mtime).slice(0, Number(url.searchParams.get('limit')) || 12) }), true;
    if (r === '/file' && m === 'GET') {
      const k = find(path); if (!k) return json(res, 404, { error: 'not found' }), true;
      const it = v.get(k)!, ext = k.split('.').pop()!.toLowerCase();
      res.setHeader('Content-Type', ({ png: 'image/png', jpg: 'image/jpeg', pdf: 'application/pdf', wav: 'audio/wav', zip: 'application/octet-stream' } as Record<string, string>)[ext] ?? 'text/plain; charset=utf-8');
      if (url.searchParams.get('download')) res.setHeader('Content-Disposition', `attachment; filename="${base(k)}"`);
      res.end(it.bytes ?? it.content ?? '');
      return true;
    }
    if (r === '/upload') {
      // X-Orbit-Name may be a relative path ("Trip/day 1.md"): its folders are kept. folder "/" = the vault's root.
      const name = cleanRel(decodeURIComponent(String(req.headers['x-orbit-name'] || 'file')));
      const folder = cleanRel(url.searchParams.get('folder') ?? '') || (url.searchParams.get('folder') === '/' ? '' : 'Files');
      const data = await raw(req);
      await new Promise((ok) => setTimeout(ok, 90 + Math.random() * 160)); // a little latency, so the progress panel shows
      if (!name || name.split('/').some((x) => x.startsWith('.'))) return json(res, 400, { error: "that file name can't be stored (hidden or invalid)" }), true;
      if (/fail/i.test(base(name))) return json(res, 400, { error: 'the mock refuses names with "fail" in them' }), true;
      const p2 = free(`${folder ? `${folder}/` : ''}${name}`);
      put2(p2, data); changed();
      return json(res, 200, entry(p2)), true;
    }
    if (r === '/import') {
      const data = await raw(req);
      await new Promise((ok) => setTimeout(ok, 900));
      const d = new Date(), pad = (n: number) => String(n).padStart(2, '0');
      const folder = cleanRel(url.searchParams.get('folder') ?? '') || `Imported/${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}${pad(d.getMinutes())}`;
      let files: { name: string; data: Buffer | null }[];
      try { files = unzip(data); } catch { return json(res, 400, { error: "that isn't a .zip file" }), true; }
      const skipped: { path: string; reason: string }[] = [];
      let imported = 0;
      for (const f of files) {
        const rel = cleanRel(f.name.replace(/ [0-9a-f]{32}(?=\.|\/|$)/g, '')); // Notion's ids go
        if (!rel || f.name.endsWith('/')) continue;
        if (rel.split('/').some((x) => x.startsWith('.'))) { if (!rel.startsWith('.obsidian/')) skipped.push({ path: f.name, reason: 'hidden' }); continue; }
        if (!f.data) { skipped.push({ path: f.name, reason: 'unsupported compression' }); continue; }
        put2(free(`${folder}/${rel}`), /\.md$/i.test(rel) ? Buffer.from(f.data.toString('utf8').replace(/%20[0-9a-f]{32}/g, '').replace(/ [0-9a-f]{32}(?=[\])|.])/g, '')) : f.data);
        imported++;
      }
      changed();
      return json(res, 200, { folder, imported, skipped }), true;
    }
    if (r === '/books' && m === 'GET') return json(res, 200, { books: [...v.keys()].filter((k) => base(k) === '_book.json').map((k) => ({ ...JSON.parse(v.get(k)!.content!), path: parent(k) })).filter((x) => x.title)
      .map((x) => ({ path: x.path, title: x.title, order: x.order, chapters: [...v.keys()].filter((k) => k.startsWith(`${x.path}/`) && k.endsWith('.md')).length, marks: marks.length })) }), true;
    if (r === '/marks' && m === 'GET') return json(res, 200, { marks: marks.filter((x) => x.path === path || x.path.startsWith(`${path}/`)) }), true;
    if (r === '/marks' && m === 'POST') {
      const ids = new Set([...(b.del || []), ...(b.set || []).map((x: any) => x.id)]);
      marks = [...marks.filter((x) => !ids.has(x.id)), ...(b.set || []).map((x: any) => ({ made: Date.now(), ...x }))];
      if (b.book && !v.has(`${b.book}/_book.json`)) v.set(`${b.book}/_book.json`, { content: JSON.stringify({ title: base(b.book) }), mtime: Date.now() });
      return changed(), json(res, 200, { marks: b.set || [] }), true;
    }
    if (r === '/dbs' && m === 'GET') return json(res, 200, { dbs: dbs() }), true;
    if (r === '/dbs' && m === 'POST') { write(`${b.path}/_database.json`, JSON.stringify({ name: b.name, description: b.description, fields: b.fields }, null, 2)); return json(res, 200, dbs().find((d) => d.path === b.path)), true; }
    if (r === '/query') {
      let rs = rows(b.path);
      if (b.text) rs = rs.filter((x) => `${x.title} ${JSON.stringify(x.props)} ${v.get(x.path)!.content}`.toLowerCase().includes(String(b.text).toLowerCase()));
      return json(res, 200, { db: dbs().find((d) => d.path === b.path), rows: rs.sort((a, x) => x.mtime - a.mtime) }), true;
    }
    if (r === '/rows') { let p2 = `${b.db}/${String(b.title).replace(/[\\/:*?"<>|]/g, ' ')}.md`; for (let i = 2; find(p2); i++) p2 = `${b.db}/${b.title} ${i}.md`; write(p2, render(b.props || {}, [], b.body || '')); return json(res, 200, note(p2)), true; }
    if (r === '/settings' && m === 'GET') return json(res, 200, { dir, defaultDir: 'C:\\Users\\you\\Documents\\Orbit Vault', sync, checklistDays }), true;
    if (r === '/settings' && m === 'PUT') { if (typeof b.dir === 'string') dir = b.dir; if (typeof b.sync === 'boolean') sync = b.sync; if (typeof b.checklistDays === 'number') checklistDays = b.checklistDays; return json(res, 200, { dir, defaultDir: 'C:\\Users\\you\\Documents\\Orbit Vault', sync, checklistDays }), true; }
    if (r === '/sync') return json(res, 200, { ok: true }), true;
    return json(res, 404, { error: 'not found' }), true;
  }, { store: v, changed });
}
