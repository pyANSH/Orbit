// SPDX-License-Identifier: GPL-3.0-or-later
// How a [[link]] in a property opens: the Notes sheet knows every path and gives it to the views inside (a context);
// the CRM's pages give their own, which opens records there and calls them by their title. A view without one shows
// links as plain text.
import { getContext, setContext } from 'svelte';

export interface NoteLinks { open: (target: string, from: string) => void; name?: (target: string, from: string) => string | undefined }
const KEY = 'orbit-note-links';
export const provideLinks = (l: NoteLinks) => setContext(KEY, l);
export const noteLinks = (): NoteLinks | undefined => getContext<NoteLinks | undefined>(KEY);
