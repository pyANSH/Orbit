// SPDX-License-Identifier: GPL-3.0-or-later
// Writes the made-up CRM vault (demo/crm-vault, written for 2027-01-04) to a folder, its dates moved to today:
//   node demo/crm-vault.mjs <out folder> [--today YYYY-MM-DD]
// The folder must be missing or empty. All names, addresses and numbers in it are fictional.
import { mkdirSync, readFileSync, readdirSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const ANCHOR = '2027-01-04'
const DAY = 86400000
const source = join(dirname(fileURLToPath(import.meta.url)), 'crm-vault')

// dayNumber: a real date as days since 1970, else NaN.
function dayNumber(s) {
  const t = /^\d{4}-\d{2}-\d{2}$/.test(s) ? Date.parse(s + 'T00:00:00Z') : NaN
  return !Number.isNaN(t) && new Date(t).toISOString().slice(0, 10) === s ? t / DAY : NaN
}

function localDay() {
  const d = new Date()
  const two = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}`
}

function stop(message) {
  console.error(message)
  process.exit(1)
}

// shiftNote moves the dates in a note's front matter and in the lines of its contact log.
function shiftNote(text, days) {
  const shift = (line) =>
    line.replace(/(?<!\d)\d{4}-\d{2}-\d{2}(?!\d)/g, (d) => {
      const n = dayNumber(d)
      return Number.isNaN(n) ? d : new Date((n + days) * DAY).toISOString().slice(0, 10)
    })
  const lines = text.split('\n')
  let i = 0
  if (lines[0].trimEnd() === '---') {
    for (i = 1; i < lines.length && lines[i].trimEnd() !== '---'; i++) lines[i] = shift(lines[i])
  }
  let log = false
  for (; i < lines.length; i++) {
    if (/^##? /.test(lines[i])) log = /^## contact log\s*$/i.test(lines[i])
    else if (log && /^[-*+] \d{4}-\d{2}-\d{2} /.test(lines[i])) lines[i] = lines[i].slice(0, 2) + shift(lines[i].slice(2, 12)) + lines[i].slice(12)
  }
  return lines.join('\n')
}

let out = ''
let today = localDay()
const args = process.argv.slice(2)
for (let i = 0; i < args.length; i++) {
  if (args[i] === '--today') today = args[++i] ?? ''
  else if (args[i].startsWith('--') || out) stop('Usage: node demo/crm-vault.mjs <out folder> [--today YYYY-MM-DD]')
  else out = args[i]
}
if (!out) stop('Usage: node demo/crm-vault.mjs <out folder> [--today YYYY-MM-DD]')
const days = dayNumber(today) - dayNumber(ANCHOR)
if (Number.isNaN(days)) stop(`Not a date (YYYY-MM-DD): ${today}`)
try {
  if (readdirSync(out).length) stop(`${out} is not empty. Nothing was written.`)
} catch (e) {
  if (e.code !== 'ENOENT') stop(`${out} can't be used: ${e.message}`)
}

const files = readdirSync(source, { recursive: true, withFileTypes: true })
  .filter((e) => e.isFile())
  .map((e) => join(e.parentPath ?? e.path, e.name))
const copies = files.map((from) => {
  const bytes = readFileSync(from)
  return [join(out, from.slice(source.length + 1)), from.endsWith('.md') ? shiftNote(bytes.toString('utf8'), days) : bytes]
})
for (const [to, data] of copies) {
  mkdirSync(dirname(to), { recursive: true })
  writeFileSync(to, data)
}
console.log(`${copies.length} files in ${out}, for ${today}`)
