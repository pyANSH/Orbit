// SPDX-License-Identifier: GPL-3.0-or-later
// Shapes of what the agent sends (docs/PROTOCOL.md 3, 22; docs/V3-API.md). Every field is optional on purpose:
// device data comes from other PCs and phones, so the UI never trusts that a field is there or well-formed.
import type { CodingStatus } from './coding';

export interface Battery { level: number; charging?: boolean; plugged?: boolean }
export interface Network { type?: string; ssid?: string; signal?: number; lanIp?: string; tailscaleIp?: string; latencyMs?: number }
export interface Location { lat: number; lon: number; accuracyM?: number; time?: string; source?: string }
export interface Cider { here: boolean; running: boolean; connected: boolean; token: boolean } // the Cider app on this Mac (PROTOCOL 22.5)
export interface Media {
  app?: string; title?: string; artist?: string; album?: string; state?: 'playing' | 'paused' | 'stopped';
  positionMs?: number; durationMs?: number; at?: string; canPrev?: boolean; canNext?: boolean; canSeek?: boolean;
  art?: string; cover?: string; output?: string;
}

export type Trust = 'everything' | 'full' | 'control' | 'ask' | 'custom';

// Upcoming (PROTOCOL 26.6): a routine about to run. pending: the device whose own pending timer this is; idle: input
// moves it.
export interface Upcoming { rule: string; name: string; what: string; at: string; idle?: boolean; pending?: string }

type IOSPermission = 'allowed' | 'ask' | 'denied';
export interface Device {
  ios?: {
    foreground: boolean; find: boolean; cameraEnabled: boolean;
    camera: IOSPermission; microphone: IOSPermission; notifications: IOSPermission;
    push: 'unavailable' | 'off' | 'on';
  };
  id: string; name?: string; kind?: string; os?: string; source?: string; agent?: boolean; online?: boolean;
  off?: boolean; // Orbit was turned off there (PROTOCOL 11.1)
  lastSeen?: string; host?: string; dns?: string; port?: number; battery?: Battery; network?: Network;
  parentId?: string; connected?: boolean; lastConnected?: string; location?: Location;
  wake?: { mac?: string; broadcast?: string }; actions?: string[]; customActions?: { id: string; label: string; output?: boolean }[];
  via?: string; note?: string; hidden?: boolean; updatedAt?: string; media?: Media;
  volume?: { level: number; muted?: boolean }; keepAwake?: boolean; pending?: { action: string; at: string };
  orbitSaver?: boolean; orbitSaverWhy?: string; powerSaver?: boolean; // Orbit power saver (PROTOCOL 18); powerSaver = the same, for older clients
  gaming?: boolean; gamingUntil?: string; // gaming mode (PROTOCOL 18.1): gamingUntil = on by hand until then, absent = a full-screen game
  codingMode?: CodingStatus; // Coding mode (PROTOCOL 53): only while the feature is on there
  look?: Look; // how it is drawn (PROTOCOL 69): absent from an older PC, and from a device nobody chose anything for
  features?: { on: string[]; off: string[] }; // a PC's feature switches (PROTOCOL 48.5): absent from a phone or an older PC
  upcoming?: Upcoming[]; // routines about to run on that PC, soonest first (PROTOCOL 26.6)
  // v3 (docs/V3-API.md 3)
  caps?: string[]; trust?: Trust; primary?: string;
  // Do Not Disturb (docs/SYNC.md 4): dndSettable = Orbit can switch it (caps "dnd"); dndFollowing = this PC can't
  // switch Windows' own and keeps Orbit's toasts quiet for that device
  dnd?: boolean; dndSettable?: boolean; dndFollowing?: string;
}

export type ActionState = 'pending' | 'done' | 'failed';
export interface Action {
  actionId: string; device: string; action: string; state: ActionState;
  message?: string; error?: string; undoUntil?: string;
}

export type CallState = 'ringing' | 'answering' | 'active' | 'ended';
export interface Call {
  phoneId: string; phoneName?: string; callId?: string; name?: string; number?: string; incoming?: boolean;
  state: CallState; since?: string;
}

export interface FeedItem {
  id: string; from?: string; fromName?: string; time?: string; key?: string; pkg?: string; app?: string;
  title?: string; text?: string; category?: string; actions?: NotifAction[];
}

// One button of a phone notification (PROTOCOL 47): index on the phone, reply = it takes typed text.
export interface NotifAction { index: number; title: string; reply?: boolean; hint?: string }

export interface Modules { calls: boolean; notifications: boolean; remote: boolean }
// Media island and sync settings (docs/SYNC.md 1, 2a).
export interface IslandPos { monitor: string; x: number; y: number }
export interface Island {
  media: boolean; thisPc: boolean; snoozeUntil: string | null; snoozedDevices: string[]; pos: IslandPos | null;
  hideAfter: number; callHideAfter: number; bar: boolean; reveal: boolean; popUp: boolean; // quiet island (2a)
  shortcuts: boolean; // The board’s shortcuts on the island (SYNC 2b)
  opening: Opening; // how the island opens and folds, on Windows and the Mac (SYNC 2a)
  side: Side; // where on the top edge the Mac Island sits (SYNC 2a)
  width: IslandWidth; // how wide the open island is
  inShare: boolean; // both islands show in screen shares and recordings (off: hidden)
  timerPill: boolean; // the old timer pill switch (SYNC 2d), kept in the config: no row since timers went in 5.1
  layout: IslandLayout; // the look an Orbit before designs draws (SYNC 2a), kept in step with the choices below
  design: string; // the look an Orbit before 5.0's choices draws (SYNC 2f), kept in step with them
  rest: string; // the look's choices (SYNC 2f, GET /api/island/look): the shape at rest (island.bar off: Hidden)
  player: string; // the open island's player layout
  shortcutStyle: 'icons' | 'tiles'; // how the shortcuts look
  background: string; // the island's background
  outline: string; // its outline
  corners: string; // its corners
  accent: string; // "#rrggbb", '' = Same as Orbit
  showTime: boolean; // the tucked-away bar shows the time (Windows, SYNC 2f; the Mac beside its notch); off by default
  showDate: boolean; // with showTime, the date before the time ("Tue 8 Dec · 21:15"; the Mac: in the left wing); off by default
  batteryRing: boolean; // one ring with every device's battery (SYNC 2e); off wherever batteryRingAt points
  batteryRingAt: RingPlace; // where it shows: in the taskbar (the default) or on the island (Windows)
  floatShortcuts: boolean; // the shortcuts float in their own pill beside the open island
  listenButtons: boolean; // Listen / Record (and a meeting's Pause, Stop) on the island, shortcuts on or off (Windows)
  floatStatus: boolean; // what is on (voice, a meeting, Claude): dots in the closed bar, a pill right of the open island (Windows)
  answerStay: 'read' | 'closed'; // Claude's answers stay as long as they take to read, or until closed
}
export type IslandLayout = 'minimal' | 'compact' | 'classic';
export type RingPlace = 'island' | 'taskbar';
export type IslandWidth = 'normal' | 'wide' | 'wider';
export type Opening = 'classic' | 'swell' | 'bouncy' | 'snappy';
export type Side = 'center' | 'left' | 'right';
export interface SyncFlags { media: boolean; dnd: boolean }

// Quiet: when one kind of notification is not shown (lib/quiet.ts): daily hours ("22:00" to "07:00", this PC's
// clock; to earlier than from = past midnight), a pause until a time, or both.
export interface Quiet { hours?: boolean; from?: string; to?: string; until?: string }

// How a PC looks (PROTOCOL 69), or a device that isn't one: form, picture and at, when it was changed (69.1). wallpaper and
// picture are ids that change with the image; devices: this PC keeps the looks of the others.
export interface Look { form?: string; finish?: string; model?: string; maker?: string; wallpaper?: string; picture?: string; devices?: boolean; phoneWallpapers?: boolean; wallpaperAt?: string; at?: string }

export interface Config {
  name?: string; kind?: string; autostart?: boolean; lanAuto?: boolean; leftHomeNotice?: boolean;
  popups?: { mode?: string; apps?: string[]; quiet?: Quiet; inOrbitOnly?: boolean }; // PROTOCOL 33
  lan?: { enabled?: boolean; port?: number; networks?: string[]; anyNetwork?: boolean; full?: boolean; labels?: Record<string, string>; notHome?: string[] };
  labs?: { screen?: boolean; iosPush?: boolean }; modules?: Partial<Modules>; lock?: { mode?: string }; lanPrompt?: boolean;
  island?: Partial<Island>; sync?: Partial<SyncFlags> & { at?: string };
  offFeatures?: string[]; paused?: boolean; orbitOff?: boolean; // features turned off, Orbit paused or off (PROTOCOL 48.3, 48.5)
  [k: string]: unknown;
}

export interface SceneStep { deviceId: string; action: string; delaySec?: number; value?: number }
export interface Scene { id: string; name: string; icon?: string; steps: SceneStep[] }

export interface Paired {
  id: string; name: string; kind?: string; os?: string; host?: string; agent?: boolean; mutual?: boolean;
  perms?: Record<string, string>; trust?: Trust; pairedAt?: string; lastSeen?: string;
}

export interface SmsMessage { body: string; time: string; inbound: boolean }
export interface SmsThread { threadId?: string; address: string; name?: string; messages: SmsMessage[] }
