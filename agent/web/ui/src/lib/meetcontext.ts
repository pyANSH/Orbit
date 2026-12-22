// SPDX-License-Identifier: GPL-3.0-or-later
// A meeting's context (PROTOCOL 49.8): the text and files the owner gives Claude for the next meeting or the one on.
// They are files in Orbit Notes' folder `folder` ("" without a vault).
import { api } from './api';
import { xhrSend } from './notes.svelte';

export interface ContextFile { name: string; size: number; read: boolean }
export interface MeetContext { text: string; files: ContextFile[]; folder?: string }

const url = '/api/voice/meeting/context';
export const FILES = '.pdf,.docx,.pptx,.md,.txt,.csv,.tsv,.json,.html,.png,.jpg,.jpeg,.gif,.webp,.srt,.vtt,.ics,.eml';

export const getContext = () => api<MeetContext>(url);
export const saveContext = (text: string) => api<MeetContext>(url, { method: 'PUT', body: { text } });
export const dropContext = (name = '') => api<MeetContext>(url + (name ? `?name=${encodeURIComponent(name)}` : ''), { method: 'DELETE' });
export const addContextFile = (file: File) => xhrSend<MeetContext>(`${url}/file`, file, { name: file.name || 'file', ok: (j) => Array.isArray(j?.files) });

// contextLine says what Claude does with it: nothing given, given for the next meeting, or read in the one on.
export function contextLine(c: MeetContext, on: boolean): string {
  if (!c.text.trim() && !c.files.length) return 'Claude answers from this first. Add it before the meeting or during it.';
  return on ? 'Claude has this for the meeting on now.' : 'Claude reads this when your next meeting starts.';
}
