<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // The Tour's animated illustrations: one SVG per scene (keyed by its id in shared/tour.json), drawn with the design
  // tokens (light and dark), animated with CSS transforms / opacity on one loop of --T (the scene length, so a paused
  // scene keeps looping smoothly). Classes and keyframes are prefixed with the scene id (.s3-win, .s14-pill).
  // still = reduced motion: no animation, every element rests on its base style — the scene's key frame.
  // The last scene ("wall", any index past the drawn ones) is the feature wall: HTML chips (TOUR_FEATURES), readable text.
  import Icon from './Icon.svelte';
  import { TOUR_FEATURES, TOUR_IDS, TOUR_SCENES } from '../lib/guide';

  let { scene, still = false, mod = 'Ctrl' }: { scene: number; still?: boolean; mod?: string } = $props();
  const modKey = $derived(mod === '⌘' ? '⌘K' : `${mod} K`);
  // each scene is drawn by its id (shared/tour.json); the last one, or any index past it, is the wall
  const id = $derived(TOUR_IDS[scene] ?? '');
  const wall = $derived(scene >= TOUR_SCENES - 1);
  // a tick inside a check circle of radius r (the scene 1 tick, scaled)
  const tick = (cx: number, cy: number, r: number) => {
    const f = r / 7;
    return `M${cx - 3.2 * f} ${cy + 0.2 * f} l${2.2 * f} ${2.2 * f} l${4.2 * f} ${-4.6 * f}`;
  };
</script>

<!-- a lucide glyph placed in scene coordinates (colour: the wrapper's `color`) -->
{#snippet ico(name: string, x: number, y: number, s: number)}
  <g transform={`translate(${x} ${y})`}><Icon {name} size={s} /></g>
{/snippet}
<!-- a check badge -->
{#snippet check(cx: number, cy: number, r: number)}
  <g><circle class="okbg" {cx} {cy} {r} /><path class="tick" d={tick(cx, cy, r)} /></g>
{/snippet}

<!-- the mirrored phone screen, 52 × 100 units from the transform's origin: home-screen icons, then a chat app that
     opens from the tapped icon, a typed line and the sent bubble. side: pc | ph (the phone follows a beat later) -->
{#snippet pmscreen(side: string)}
  <rect class="scr" x="0" y="0" width="52" height="100" rx="7" />
  <rect class="ln f" x="5" y="4" width="12" height="2.5" rx="1.25" /><rect class="ln f" x="38" y="4" width="9" height="2.5" rx="1.25" />
  {#each [0, 1, 2] as r (r)}
    {#each [0, 1, 2] as c (c)}<rect class="pm-ic i{(r + c) % 3}" x={5 + c * 16} y={12 + r * 16} width="11" height="11" rx="3" />{/each}
  {/each}
  <rect class="ln f" x="14" y="90" width="24" height="3" rx="1.5" />
  <g class="phone_mirror-open {side}">
    <rect class="pm-bg" x="0" y="0" width="52" height="100" rx="7" />
    <rect class="tbar" x="0" y="0" width="52" height="14" rx="7" /><rect class="tbar" x="0" y="7" width="52" height="7" />
    <circle class="soft" cx="8" cy="7" r="4" /><rect class="ln" x="15" y="5.5" width="20" height="3" rx="1.5" />
    <rect class="ncard" x="4" y="20" width="32" height="11" rx="5.5" /><rect class="ln" x="8" y="24" width="22" height="3" rx="1.5" />
    <rect class="ncard" x="4" y="35" width="24" height="11" rx="5.5" /><rect class="ln" x="8" y="39" width="14" height="3" rx="1.5" />
    <g class="phone_mirror-out {side}">
      <rect class="bubble" x="18" y="52" width="30" height="11" rx="5.5" /><rect class="ln hi" x="22" y="56" width="20" height="3" rx="1.5" />
    </g>
    <rect class="rowbg" x="4" y="84" width="44" height="11" rx="5.5" />
    <rect class="ln hi phone_mirror-ty {side}" x="8" y="88" width="26" height="3" rx="1.5" />
  </g>
  <circle class="tap phone_mirror-tap {side}" cx="26.5" cy="17.5" r="6" />
{/snippet}

<div class="art" class:still class:wallart={wall} aria-hidden={wall ? undefined : 'true'}>
  <svg class="orbit" viewBox="0 0 100 100" preserveAspectRatio="xMidYMid slice" aria-hidden="true">
    <circle class="o1" cx="50" cy="50" r="46" /><circle class="o2" cx="50" cy="50" r="30" />
    <g class="sat"><circle cx="50" cy="4" r="1.3" /></g>
  </svg>

  {#if id === 's0'}
    <!-- Calls & texts: the phone rings, the call pill drops onto the laptop, a tap answers, sound plays on the PC -->
    <svg viewBox="0 0 360 220">
      <g class="ripples">
        <circle class="rip" cx="72" cy="100" r="44" /><circle class="rip r2" cx="72" cy="100" r="44" />
      </g>
      <g class="s0-phone">
        <rect class="dev" x="40" y="40" width="64" height="120" rx="13" />
        <rect class="scr" x="46" y="50" width="52" height="100" rx="8" />
        <circle class="soft" cx="72" cy="82" r="12" />
        <rect class="ln" x="58" y="101" width="28" height="5" rx="2.5" />
        <rect class="ln f" x="62" y="110" width="20" height="4" rx="2" />
        <circle class="ok" cx="61" cy="134" r="7" /><circle class="no" cx="83" cy="134" r="7" />
      </g>

      <rect class="dev" x="160" y="38" width="176" height="112" rx="9" />
      <rect class="scr" x="168" y="46" width="160" height="96" rx="5" />
      <rect class="dev" x="148" y="150" width="200" height="10" rx="5" />

      <g class="s0-pill">
        <rect class="glass" x="196" y="54" width="104" height="28" rx="14" />
        <circle class="soft" cx="211" cy="68" r="8" />
        <rect class="ln" x="223" y="62" width="34" height="4.5" rx="2" />
        <rect class="ln f" x="223" y="70" width="22" height="3.5" rx="1.75" />
        <circle class="ok" cx="270" cy="68" r="7" />
        <circle class="no s0-no" cx="287" cy="68" r="7" />
      </g>
      <circle class="tap s0-tap" cx="270" cy="68" r="7" />
      <path class="cur s0-cur" d="M0 0 L0 15 L4 11 L7 18 L10 17 L7 10 L12 10 Z" />

      <g class="s0-waves">
        {#each [0, 1, 2, 3, 4, 5, 6] as i (i)}<rect class="bar b{i % 4}" x={227 + i * 7} y="94" width="4" height="22" rx="2" />{/each}
      </g>
      <g class="s0-msg">
        <rect class="bubble" x="178" y="118" width="74" height="18" rx="9" />
        <rect class="ln" x="186" y="125" width="44" height="4" rx="2" />
      </g>
    </svg>
  {:else if id === 's1'}
    <!-- Copy here, paste there: a selection is copied on the phone, flies to the laptop, a file drops in -->
    <svg viewBox="0 0 360 220">
      <rect class="dev" x="40" y="40" width="64" height="120" rx="13" />
      <rect class="scr" x="46" y="50" width="52" height="100" rx="8" />
      <rect class="s1-sel" x="52" y="69" width="42" height="11" rx="3" />
      <rect class="ln" x="55" y="62" width="36" height="4" rx="2" />
      <rect class="ln hi" x="55" y="72.5" width="34" height="4" rx="2" />
      <rect class="ln" x="55" y="83" width="38" height="4" rx="2" />
      <rect class="ln" x="55" y="93" width="26" height="4" rx="2" />
      <g class="s1-copied">
        <rect class="chipbg" x="50" y="112" width="44" height="15" rx="7.5" />
        <text class="chiptx" x="72" y="122.5" text-anchor="middle">Copied</text>
      </g>

      <rect class="dev" x="160" y="38" width="176" height="112" rx="9" />
      <rect class="scr" x="168" y="46" width="160" height="96" rx="5" />
      <rect class="dev" x="148" y="150" width="200" height="10" rx="5" />
      <rect class="ln f" x="180" y="58" width="60" height="4" rx="2" />
      <rect class="ln s1-paste" x="180" y="70" width="80" height="5" rx="2.5" />
      <rect class="s1-caret" x="263" y="68" width="1.6" height="9" rx=".8" />

      <g class="s1-clip">
        <rect class="card" x="58" y="64" width="34" height="22" rx="5" />
        <rect class="ln hi" x="63" y="70" width="24" height="3.5" rx="1.75" />
        <rect class="ln" x="63" y="77" width="16" height="3" rx="1.5" />
      </g>

      <g class="s1-file">
        <path class="doc" d="M286 88 h16 l8 8 v24 a3 3 0 0 1 -3 3 h-21 a3 3 0 0 1 -3 -3 v-29 a3 3 0 0 1 3 -3 z" />
        <path class="fold" d="M302 88 v8 h8" />
        <rect class="ln" x="288" y="104" width="16" height="3" rx="1.5" />
        <rect class="ln" x="288" y="110" width="11" height="3" rx="1.5" />
      </g>
      <g class="s1-ok">
        <circle class="okbg" cx="312" cy="122" r="7" />
        <path class="tick" d="M308.8 122.2 l2.2 2.2 l4.2 -4.6" />
      </g>
    </svg>
  {:else if id === 's2'}
    <!-- Never lose your phone: it rings, the batteries fill, and it says where it was last -->
    <svg viewBox="0 0 360 220">
      <g class="ripples">
        <circle class="rip" cx="180" cy="100" r="46" /><circle class="rip r2" cx="180" cy="100" r="46" /><circle class="rip r3" cx="180" cy="100" r="46" />
      </g>
      <g class="s2-phone">
        <rect class="dev" x="148" y="40" width="64" height="120" rx="13" />
        <rect class="scr" x="154" y="50" width="52" height="100" rx="8" />
        <circle class="s2-glow" cx="180" cy="94" r="15" />
        <path class="bell" d="M174 98 v-6 a6 6 0 0 1 12 0 v6 l2 2 h-16 z M178 102.5 a2 2 0 0 0 4 0" />
      </g>

      {#each [[62, 92, 72, 'Laptop'], [298, 92, 88, 'Desk'], [298, 158, 54, 'Buds']] as [cx, cy, lv, nm], k (k)}
        <g class="batt">
          <circle class="trk" cx={cx} cy={cy} r="20" />
          <circle class="lvl l{k}" cx={cx} cy={cy} r="20" pathLength="100" />
          <text class="pct" x={cx} y={Number(cy) + 4} text-anchor="middle">{lv}%</text>
          <text class="nm" x={cx} y={Number(cy) + 34} text-anchor="middle">{nm}</text>
        </g>
      {/each}

      <g class="s2-where">
        <rect class="glass" x="112" y="172" width="136" height="24" rx="12" />
        <circle class="pinbg" cx="126" cy="184" r="6" />
        <text class="where" x="138" y="188">Bedroom · 2 min ago</text>
      </g>
    </svg>
  {:else if id === 's3'}
    <!-- Use one PC from another: an app window lifts off the desktop, lands on the laptop, goes full screen -->
    <svg viewBox="0 0 360 220">
      <rect class="dev" x="16" y="34" width="156" height="102" rx="8" />
      <rect class="scr" x="23" y="41" width="142" height="88" rx="4" />
      <rect class="dev" x="84" y="136" width="20" height="14" />
      <rect class="dev" x="64" y="150" width="60" height="6" rx="3" />
      <rect class="ghost" x="40" y="58" width="84" height="54" rx="4" />

      <path class="link" d="M150 156 C 190 186, 230 186, 270 162" />

      <rect class="dev" x="196" y="48" width="152" height="100" rx="8" />
      <rect class="scr" x="204" y="56" width="136" height="84" rx="4" />
      <rect class="dev" x="186" y="148" width="172" height="9" rx="4.5" />

      <g class="s3-win">
        <rect class="card" x="40" y="58" width="84" height="54" rx="4" />
        <rect class="tbar" x="40" y="58" width="84" height="9" rx="4" />
        <circle class="no" cx="117" cy="62.5" r="2" />
        <rect class="ln hi" x="47" y="74" width="30" height="3.5" rx="1.75" />
        <rect class="ln" x="53" y="81" width="44" height="3.5" rx="1.75" />
        <rect class="ln" x="53" y="88" width="36" height="3.5" rx="1.75" />
        <rect class="ln hi" x="47" y="95" width="22" height="3.5" rx="1.75" />
        <rect class="ln" x="47" y="102" width="40" height="3.5" rx="1.75" />
      </g>
      <path class="cur s3-cur" d="M0 0 L0 15 L4 11 L7 18 L10 17 L7 10 L12 10 Z" />

      <g class="s3-fps">
        <rect class="chipbg" x="294" y="28" width="50" height="16" rx="8" />
        <text class="chiptx" x="319" y="39.5" text-anchor="middle">60 fps</text>
      </g>
    </svg>
  {:else if id === 's4'}
    <!-- Music & calls, quietly: a slim bar at the top of the screen opens into the island -->
    <svg viewBox="0 0 360 220">
      <defs>
        <linearGradient id="tour-art-g" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0" stop-color="#34d399" /><stop offset="1" stop-color="#6366f1" />
        </linearGradient>
      </defs>
      <rect class="dev" x="34" y="20" width="292" height="170" rx="11" />
      <rect class="scr" x="42" y="28" width="276" height="154" rx="6" />
      <rect class="faux" x="60" y="80" width="110" height="76" rx="5" />
      <rect class="faux" x="186" y="96" width="112" height="64" rx="5" />

      <rect class="s4-bar" x="152" y="33" width="56" height="5" rx="2.5" />
      <g class="s4-isl">
        <rect class="island" x="104" y="32" width="152" height="44" rx="22" />
        <g class="s4-music">
          <rect x="112" y="38" width="32" height="32" rx="9" fill="url(#tour-art-g)" />
          <rect class="il" x="151" y="43" width="54" height="5" rx="2.5" />
          <rect class="il f" x="151" y="52" width="36" height="4" rx="2" />
          <rect class="il f" x="151" y="62" width="60" height="2.5" rx="1.25" />
          <rect class="ilive s4-prog" x="151" y="62" width="60" height="2.5" rx="1.25" />
          {#each [0, 1, 2, 3] as i (i)}<rect class="bar b{i}" x={222 + i * 6} y="43" width="3.5" height="20" rx="1.75" />{/each}
        </g>
        <g class="s4-call">
          <circle class="soft" cx="128" cy="54" r="13" />
          <rect class="il" x="151" y="46" width="44" height="5" rx="2.5" />
          <rect class="il f" x="151" y="55" width="28" height="4" rx="2" />
          <circle class="ok" cx="222" cy="54" r="9" /><circle class="no" cx="243" cy="54" r="9" />
        </g>
      </g>
      <path class="cur s4-cur" d="M0 0 L0 15 L4 11 L7 18 L10 17 L7 10 L12 10 Z" />
    </svg>
  {:else if id === 's5'}
    <!-- One tap for everything: type or tap "Goodnight", every device locks, goes quiet, sleeps -->
    <svg viewBox="0 0 360 220">
      <rect class="glass" x="64" y="16" width="232" height="30" rx="15" />
      <circle class="mag" cx="84" cy="31" r="5" /><path class="mag" d="M87.6 34.6 l3.4 3.4" />
      <text class="typed" x="100" y="35.5">goodnight</text>
      <rect class="s5-cover" x="98" y="20" width="72" height="22" />
      <rect class="s5-caret" x="100" y="24" width="1.5" height="14" rx=".75" />
      <rect class="kbdbg" x="244" y="23" width="42" height="16" rx="5" />
      <text class="kbdtx" x="265" y="34.5" text-anchor="middle">{modKey}</text>

      <g class="s5-tile">
        <rect class="tile" x="36" y="70" width="104" height="104" rx="22" />
        <path class="moon" d="M96 104 a16 16 0 1 1 -18 -18 a12.5 12.5 0 0 0 18 18 z" />
        <text class="tilet" x="88" y="152" text-anchor="middle">Goodnight</text>
      </g>
      <rect class="s5-ring" x="32" y="66" width="112" height="112" rx="25" />

      {#each [['Desk', 'Locked'], ['Laptop', 'Asleep'], ['Pixel', 'Silent']] as [nm, st], k (k)}
        <g class="row r{k}">
          <rect class="rowbg" x="162" y={72 + k * 36} width="168" height="28" rx="14" />
          {#if k === 0}<rect class="glyph" x="176" y={80 + k * 36} width="15" height="10" rx="2" />
          {:else if k === 1}<rect class="glyph" x="177" y={80 + k * 36} width="13" height="9" rx="2" /><rect class="glyph" x="174" y={90 + k * 36} width="19" height="2" rx="1" />
          {:else}<rect class="glyph" x="179" y={78 + k * 36} width="9" height="15" rx="2.5" />{/if}
          <text class="rown" x="202" y={90 + k * 36}>{nm}</text>
          <g class="st">
            <circle class="stdot" cx="262" cy={86 + k * 36} r="3" />
            <text class="stx" x="270" y={90 + k * 36}>{st}</text>
          </g>
        </g>
      {/each}
    </svg>
  {:else if id === 's10'}
    <!-- Left something behind: the phone walks away from the earbuds and a tag at home, the distance grows, the phone
         buzzes and says where they were left -->
    <svg viewBox="0 0 360 220">
      <defs><clipPath id="tour-s10-clip"><rect class="s10-clipr" x="104" y="126" width="136" height="20" /></clipPath></defs>
      <ellipse class="s10-home" cx="70" cy="150" rx="46" ry="11" />
      <g class="s10-pin">{@render ico('map_pin', 57, 90, 26)}</g>
      <text class="nm" x="70" y="178" text-anchor="middle">Home</text>
      <circle class="btnc" cx="50" cy="136" r="13" /><g class="gl">{@render ico('headphones', 43, 129, 14)}</g>
      <circle class="btnc" cx="90" cy="136" r="13" /><g class="gl">{@render ico('tag', 83, 129, 14)}</g>
      <g class="s10-dg" clip-path="url(#tour-s10-clip)"><path class="s10-dist" d="M108 136 H236" /></g>
      <text class="s10-m" x="172" y="128" text-anchor="middle">120 m</text>
      <g class="s10-ph">
        <g class="s10-buzz">
          <rect class="dev" x="240" y="104" width="34" height="62" rx="8" />
          <rect class="scr" x="244" y="111" width="26" height="48" rx="5" />
          <circle class="s10-glow" cx="257" cy="133" r="8" />
          <rect class="ln f" x="250" y="148" width="14" height="3" rx="1.5" />
        </g>
      </g>
      <g class="s10-alert">
        <rect class="glass" x="168" y="24" width="168" height="40" rx="13" />
        <circle class="soft" cx="189" cy="44" r="12" />
        <g class="gl2">{@render ico('headphones', 182, 37, 14)}</g>
        <text class="alt" x="208" y="41.5">Buds left at Home</text>
        <text class="alts" x="208" y="54">Find Hub · 120 m away</text>
      </g>
    </svg>
  {:else if id === 's11'}
    <!-- Your music, any device: play on the PC starts the phone's music, the output flips to headphones, the volume
         goes up on both -->
    <svg viewBox="0 0 360 220">
      <defs>
        <linearGradient id="tour-art-g11" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0" stop-color="#f59e0b" /><stop offset="1" stop-color="#ec4899" />
        </linearGradient>
      </defs>
      <rect class="dev" x="24" y="38" width="176" height="112" rx="9" />
      <rect class="scr" x="32" y="46" width="160" height="96" rx="5" />
      <rect class="dev" x="12" y="150" width="200" height="10" rx="5" />
      <rect class="rowbg" x="44" y="56" width="136" height="76" rx="8" />
      <rect x="52" y="64" width="30" height="30" rx="6" fill="url(#tour-art-g11)" />
      <rect class="ln" x="90" y="70" width="56" height="5" rx="2.5" />
      <rect class="ln f" x="90" y="79" width="36" height="4" rx="2" />
      <rect class="ln f" x="52" y="102" width="120" height="3" rx="1.5" />
      <rect class="s11-prog" x="52" y="102" width="120" height="3" rx="1.5" />
      <g class="gl">{@render ico('previous', 57, 113, 10)}{@render ico('next', 93, 113, 10)}</g>
      <circle class="ok" cx="80" cy="118" r="9" />
      <path class="pp s11-play" d="M77 113.5 v9 l7.5 -4.5 z" />
      <g class="s11-pause"><rect class="pp" x="76.3" y="114" width="2.8" height="8" rx="1" /><rect class="pp" x="80.9" y="114" width="2.8" height="8" rx="1" /></g>
      <circle class="tap s11-tap" cx="80" cy="118" r="9" />
      <g class="gl">{@render ico('volume_down', 109, 113, 10)}</g>
      <rect class="ln f" x="124" y="116.5" width="48" height="3" rx="1.5" />
      <rect class="s11-vf" x="124" y="116.5" width="48" height="3" rx="1.5" />
      <circle class="s11-kn" cx="162.4" cy="118" r="4" />

      <rect class="dev" x="260" y="40" width="64" height="120" rx="13" />
      <rect class="scr" x="266" y="50" width="52" height="100" rx="8" />
      <g class="s11-art"><rect x="274" y="58" width="36" height="36" rx="7" fill="url(#tour-art-g11)" /></g>
      <rect class="ln" x="276" y="100" width="32" height="4.5" rx="2.25" />
      <rect class="ln f" x="280" y="108" width="24" height="3.5" rx="1.75" />
      <g class="s11-eq">{#each [0, 1, 2, 3] as i (i)}<rect class="bar b{i}" x={284 + i * 5} y="114" width="3" height="12" rx="1.5" />{/each}</g>
      <rect class="ln f" x="274" y="133" width="36" height="2.5" rx="1.25" />
      <rect class="s11-prog" x="274" y="133" width="36" height="2.5" rx="1.25" />
      <g class="s11-vp">
        <rect class="vpbg" x="310" y="62" width="7" height="44" rx="3.5" />
        <rect class="s11-vpf" x="310" y="62" width="7" height="44" rx="3.5" />
      </g>

      <g class="s11-out">
        <rect class="glass" x="236" y="172" width="112" height="24" rx="12" />
        <g class="s11-oa"><g class="gl2">{@render ico('speaker', 248, 178, 12)}</g><text class="chip2" x="266" y="187.5">Speakers</text></g>
        <g class="s11-ob"><g class="gl2">{@render ico('headphones', 248, 178, 12)}</g><text class="chip2" x="266" y="187.5">Headphones</text></g>
      </g>
      <path class="cur s11-cur" d="M0 0 L0 15 L4 11 L7 18 L10 17 L7 10 L12 10 Z" />
    </svg>
  {:else if id === 's14'}
    <!-- Connects any way it can: anywhere (Tailscale), home Wi-Fi, Bluetooth with no internet — each lights up and
         checks in turn; always encrypted -->
    <svg viewBox="0 0 360 220">
      {#each ['M126 92 C 156 22, 236 22, 264 92', 'M126 104 H264', 'M126 116 C 156 186, 236 186, 264 116'] as d, k (k)}
        <path class="p14" {d} />
        <path class="p14on o{k}" {d} />
      {/each}
      <rect class="dev" x="22" y="70" width="100" height="64" rx="7" />
      <rect class="scr" x="28" y="76" width="88" height="52" rx="4" />
      <rect class="ln hi" x="36" y="86" width="34" height="3.5" rx="1.75" />
      <rect class="ln" x="36" y="94" width="56" height="3.5" rx="1.75" />
      <rect class="ln f" x="36" y="102" width="44" height="3.5" rx="1.75" />
      <rect class="dev" x="12" y="134" width="120" height="7" rx="3.5" />
      <rect class="dev" x="266" y="58" width="50" height="92" rx="10" />
      <rect class="scr" x="271" y="66" width="40" height="76" rx="6" />
      <rect class="ln hi" x="277" y="78" width="22" height="3" rx="1.5" />
      <rect class="ln" x="277" y="85" width="28" height="3" rx="1.5" />
      <rect class="ln f" x="277" y="92" width="18" height="3" rx="1.5" />
      {#each [['globe', 'Anywhere', 39.5], ['wifi', 'Wi‑Fi', 104], ['bluetooth', 'Bluetooth', 168.5]] as [ic, lb, cy], k (k)}
        {@const y = Number(cy)}
        <g class="s14-pill k{k}">
          <rect class="rowbg" x="157" y={y - 11} width="76" height="22" rx="11" />
          <g class="gl2">{@render ico(String(ic), 165, y - 6, 12)}</g>
          <text class="chip2" x="182" y={y + 3.2}>{lb}</text>
        </g>
        <g class="s14-ck c{k}">{@render check(233, y - 9, 6)}</g>
      {/each}
      <g class="s14-lock">
        <rect class="glass" x="118" y="190" width="124" height="20" rx="10" />
        <g class="gl2">{@render ico('lock', 127, 194, 12)}</g>
        <text class="chip2" x="144" y="203.5">End-to-end encrypted</text>
      </g>
    </svg>
  {:else if id === 'phone_mirror'}
    <!-- Your phone on your PC: the phone's screen opens in a window on the laptop; a click there taps the phone, the
         chat app opens on both, words typed on the PC land in it and send -->
    <svg viewBox="0 0 360 220">
      <rect class="dev" x="16" y="26" width="214" height="136" rx="9" />
      <rect class="scr" x="24" y="34" width="198" height="120" rx="5" />
      <rect class="dev" x="4" y="162" width="238" height="10" rx="5" />
      <rect class="faux" x="34" y="46" width="44" height="30" rx="4" />
      <rect class="faux" x="158" y="98" width="54" height="44" rx="4" />
      <path class="link" d="M234 104 H266" />

      <g class="phone_mirror-win">
        <rect class="card" x="88" y="36" width="58" height="114" rx="6" />
        <rect class="tbar" x="88" y="36" width="58" height="9" rx="4" />
        <circle class="no" cx="140" cy="40.5" r="2" />
        <g transform="translate(92.5 49) scale(.94)">{@render pmscreen('pc')}</g>
      </g>

      <rect class="dev" x="270" y="44" width="64" height="120" rx="13" />
      <g transform="translate(276 54)">{@render pmscreen('ph')}</g>
      <path class="cur phone_mirror-cur" d="M0 0 L0 15 L4 11 L7 18 L10 17 L7 10 L12 10 Z" />
    </svg>
  {:else if id === 'meetings'}
    <!-- Never late for a meeting: the phone's calendar event flies onto the island five minutes early; Join opens the
         call -->
    <svg viewBox="0 0 360 220">
      <defs>
        <linearGradient id="tour-art-gm" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0" stop-color="#60a5fa" /><stop offset="1" stop-color="#6366f1" />
        </linearGradient>
      </defs>
      <rect class="dev" x="16" y="24" width="236" height="150" rx="10" />
      <rect class="scr" x="24" y="32" width="220" height="134" rx="6" />
      <rect class="dev" x="4" y="174" width="260" height="9" rx="4.5" />
      <rect class="faux" x="40" y="96" width="86" height="58" rx="5" />
      <rect class="faux" x="140" y="106" width="88" height="48" rx="5" />

      <g class="meetings-isl">
        <rect class="island" x="40" y="38" width="188" height="44" rx="22" />
        <rect x="48" y="45" width="30" height="30" rx="9" fill="url(#tour-art-gm)" />
        <g class="isl-ic">{@render ico('bell', 55, 52, 16)}</g>
        <text class="isl-t" x="86" y="57">Standup in 5 min</text>
        <text class="isl-s" x="86" y="70">Meet · 10:00</text>
        <g class="meetings-join">
          <rect class="isl-btn" x="184" y="49" width="36" height="22" rx="11" />
          <text class="isl-btx" x="202" y="63.2" text-anchor="middle">Join</text>
        </g>
      </g>
      <circle class="tap meetings-tap" cx="202" cy="60" r="11" />

      <g class="meetings-call">
        <rect class="card" x="70" y="90" width="128" height="66" rx="6" />
        <rect class="tbar" x="70" y="90" width="128" height="9" rx="4" />
        <circle class="no" cx="191" cy="94.5" r="2" />
        {#each [[76, 103], [136, 103], [76, 129], [136, 129]] as [x, y], k (k)}
          <rect class="mini" {x} {y} width="56" height="23" rx="3" />
          <circle class="soft" cx={x + 28} cy={y + 11.5} r="6.5" />
        {/each}
      </g>

      <rect class="dev" x="276" y="48" width="64" height="120" rx="13" />
      <rect class="scr" x="282" y="58" width="52" height="100" rx="8" />
      <rect class="ln" x="288" y="66" width="22" height="3.5" rx="1.75" />
      {#each [78, 98, 118, 138] as y (y)}<rect class="ln f" x="288" {y} width="40" height="1.2" rx=".6" />{/each}
      <rect class="meetings-ev" x="292" y="82" width="36" height="22" rx="4" />
      <text class="meetings-evt" x="296" y="92">Standup</text>
      <text class="meetings-evs" x="296" y="100">10:00</text>
      <rect class="ncard" x="292" y="122" width="36" height="14" rx="4" />
      <g class="meetings-fly">
        <rect class="meetings-ev" x="292" y="82" width="36" height="22" rx="4" />
        <text class="meetings-evt" x="296" y="92">Standup</text>
      </g>
      <path class="cur meetings-cur" d="M0 0 L0 15 L4 11 L7 18 L10 17 L7 10 L12 10 Z" />
    </svg>
  {:else if id === 'dev'}
    <!-- Built for developers: a build runs on the other PC and its output streams in here; when it finishes the phone
         pings, and its localhost app is one click away -->
    <svg viewBox="0 0 360 220">
      <rect class="term" x="16" y="24" width="214" height="156" rx="9" />
      <rect class="term-bar" x="16" y="24" width="214" height="18" rx="9" /><rect class="term-bar" x="16" y="33" width="214" height="9" />
      <circle cx="28" cy="33" r="2.6" fill="#f87171" /><circle cx="37" cy="33" r="2.6" fill="#fbbf24" /><circle cx="46" cy="33" r="2.6" fill="#34d399" />
      <text class="term-ti" x="123" y="36" text-anchor="middle">Laptop · ~/app</text>
      <text class="term-tx mono" x="26" y="58"><tspan class="term-pr">$</tspan> npm run build</text>
      <rect class="dev-type" x="35" y="49" width="84" height="12" />
      <g class="dev-lines">
        {#each [['g', 90], ['w', 120], ['w', 70], ['w', 140], ['g', 60], ['w', 110], ['w', 84]] as [c, w], k (k)}
          <rect class="term-l {c}" x="26" y={67 + k * 12} width="5" height="4" rx="1" />
          <rect class="term-l" x="35" y={67 + k * 12} width={w} height="4" rx="2" />
        {/each}
      </g>
      <rect class="dev-cover" x="22" y="63" width="204" height="86" />
      <text class="term-ok mono dev-ok" x="26" y="166">✓ Built in 41 s</text>

      <path class="link" d="M234 110 H268" />
      <circle class="dev-pulse" cx="0" cy="0" r="3.5" />
      <g class="dev-rips"><circle class="rip" cx="304" cy="106" r="30" /><circle class="rip r2" cx="304" cy="106" r="30" /></g>
      <g class="dev-ph">
        <rect class="dev" x="272" y="46" width="64" height="120" rx="13" />
        <rect class="scr" x="278" y="56" width="52" height="100" rx="8" />
        <text class="dev-clock" x="304" y="82" text-anchor="middle">9:41</text>
        <g class="dev-note">
          <rect class="ncard" x="280" y="94" width="48" height="30" rx="6" />
          {@render check(288, 103, 4.5)}
          <text class="alts" x="295" y="106">Laptop</text>
          <text class="dev-nt" x="284" y="118">Build done</text>
        </g>
      </g>
      <g class="dev-chip">
        <rect class="glass" x="38" y="190" width="146" height="22" rx="11" />
        <g class="gl2">{@render ico('globe', 47, 195, 12)}</g>
        <text class="chip2" x="64" y="204.3">localhost:5173 · Open</text>
      </g>
    </svg>
  {:else if id === 'audio'}
    <!-- Your phone, the PC's mic: you talk into the phone and the PC hears it; then the PC's sound flows on to your
         earbuds -->
    <svg viewBox="0 0 360 220">
      <rect class="dev" x="16" y="46" width="64" height="120" rx="13" />
      <rect class="scr" x="22" y="56" width="52" height="100" rx="8" />
      <circle class="soft" cx="48" cy="88" r="17" />
      <g class="gl2">{@render ico('mic', 39, 79, 18)}</g>
      <text class="nm" x="48" y="146" text-anchor="middle">Pixel mic</text>

      <rect class="dev" x="128" y="40" width="136" height="96" rx="8" />
      <rect class="scr" x="134" y="46" width="124" height="84" rx="4" />
      <rect class="dev" x="188" y="136" width="16" height="9" />
      <rect class="dev" x="172" y="145" width="48" height="5" rx="2.5" />
      {#each [['mic', 'Pixel mic'], ['headphones', 'Buds']] as [ic, lb], k (k)}
        {@const y = 56 + k * 38}
        <rect class="rowbg" x="142" {y} width="108" height="26" rx="13" />
        <g class="gl2">{@render ico(ic, 150, y + 7, 12)}</g>
        <text class="chip2" x="167" y={y + 16}>{lb}</text>
      {/each}

      <circle class="btnc" cx="318" cy="96" r="22" />
      <g class="gl">{@render ico('headphones', 307, 85, 22)}</g>
      <text class="nm" x="318" y="134" text-anchor="middle">Buds</text>
      <path class="link" d="M84 96 H124" />
      <path class="link" d="M268 96 H294" />

      <g class="audio-a">
        <g class="audio-rips"><circle class="rip" cx="48" cy="88" r="17" /><circle class="rip r2" cx="48" cy="88" r="17" /></g>
        {#each [0, 1, 2, 3, 4] as i (i)}<rect class="bar b{i % 4}" x={34 + i * 6} y="112" width="4" height="16" rx="2" />{/each}
        {#each [0, 1, 2] as i (i)}<circle class="audio-pk a k{i}" cx="0" cy="0" r="2.4" />{/each}
        <rect class="audio-hl" x="142" y="56" width="108" height="26" rx="13" />
        {#each [0, 1, 2] as i (i)}<rect class="bar b{i}" x={226 + i * 5} y="62" width="3" height="14" rx="1.5" />{/each}
      </g>
      <g class="audio-b">
        {#each [0, 1, 2] as i (i)}<circle class="audio-pk b k{i}" cx="0" cy="0" r="2.4" />{/each}
        <rect class="audio-hl" x="142" y="94" width="108" height="26" rx="13" />
        {#each [0, 1, 2] as i (i)}<rect class="bar b{i + 1}" x={226 + i * 5} y="100" width="3" height="14" rx="1.5" />{/each}
        <circle class="rip" cx="318" cy="96" r="22" /><circle class="rip r2" cx="318" cy="96" r="22" />
      </g>
    </svg>
  {:else if wall}
    <!-- And everything else: a wall of feature chips pops in, then gently breathes (HTML, for crisp text) -->
    <ul class="wall" aria-label="Also in Orbithread">
      {#each TOUR_FEATURES as f, k (f.label)}
        <li class="feat" style:--k={k}>
          <span class="fi"><Icon name={f.icon} size={12} /></span>
          <span class="fl">{f.label}</span>
          {#if f.kbd}<kbd class="fk">{modKey}</kbd>{/if}
        </li>
      {/each}
    </ul>
  {/if}
</div>

<style>
  .art {
    --T: 4.5s; --pop: cubic-bezier(.34, 1.56, .64, 1); --io: cubic-bezier(.65, 0, .35, 1); --out: cubic-bezier(.2, .8, .2, 1);
    position: relative; width: 100%; aspect-ratio: 360 / 220; isolation: isolate;
  }
  .art > svg:not(.orbit) { position: relative; width: 100%; height: 100%; overflow: visible; }
  /* lowest specificity (scoped *): per-element origins below win */
  * { transform-box: fill-box; transform-origin: 50% 50%; }
  text { font-family: var(--font); }

  /* background orbit: a slow dashed ring with a satellite */
  .orbit { position: absolute; inset: -10% 10%; width: 80%; height: 120%; z-index: -1; opacity: .7; }
  .orbit circle { fill: none; stroke: var(--line); stroke-width: .35; }
  .o1 { stroke-dasharray: 1 2.4; }
  .o2 { opacity: .6; }
  .sat { transform-box: view-box; transform-origin: 50px 50px; animation: spin 24s linear infinite; }
  .sat circle { fill: var(--live); stroke: none; filter: drop-shadow(0 0 1.5px var(--live)); }
  @keyframes spin { to { transform: rotate(360deg); } }

  /* shared shapes */
  .dev { fill: var(--raised); stroke: var(--line); stroke-width: 1.5; }
  .scr { fill: var(--bg); }
  .ln { fill: var(--line); }
  .ln.f { fill: color-mix(in srgb, var(--line) 70%, transparent); }
  .ln.hi { fill: color-mix(in srgb, var(--live) 70%, var(--line)); }
  .soft { fill: color-mix(in srgb, var(--live) 28%, var(--raised)); }
  .ok { fill: var(--live); }
  .no { fill: var(--danger); }
  .glass { fill: var(--surface); stroke: var(--line); stroke-width: 1.2; filter: drop-shadow(0 6px 10px rgb(0 0 0 / .25)); }
  .card { fill: var(--surface); stroke: color-mix(in srgb, var(--live) 60%, var(--line)); stroke-width: 1.2; }
  .chipbg { fill: var(--live); }
  .chiptx { fill: var(--accent-text); font-size: 8.5px; font-weight: 600; }
  .cur { fill: var(--text); stroke: var(--bg); stroke-width: 1.2; stroke-linejoin: round; }
  .tap { fill: none; stroke: var(--live); stroke-width: 2; opacity: 0; }
  .bar { fill: var(--live); transform-origin: 50% 100%; animation: eq .8s var(--io) infinite alternate; }
  .bar.b1 { animation-delay: -.3s; } .bar.b2 { animation-delay: -.55s; } .bar.b3 { animation-delay: -.15s; }
  @keyframes eq { from { transform: scaleY(.25); } to { transform: scaleY(1); } }
  .rip { fill: none; stroke: var(--live); stroke-width: 1.5; opacity: 0; animation: rip 1.5s var(--out) infinite; }
  .rip.r2 { animation-delay: .5s; } .rip.r3 { animation-delay: 1s; }
  @keyframes rip { from { transform: scale(.75); opacity: .7; } to { transform: scale(2.1); opacity: 0; } }

  /* ---- 0: calls & texts ---- */
  .s0-phone { animation: s0-ring var(--T) linear infinite; }
  @keyframes s0-ring {
    0%, 30%, 100% { transform: rotate(0); }
    3%, 11%, 19% { transform: rotate(-5deg); } 7%, 15%, 23% { transform: rotate(5deg); } 27% { transform: rotate(0); }
  }
  .art:not(.still) .ripples { animation: s0-rips var(--T) linear infinite; }
  @keyframes s0-rips { 0%, 40% { opacity: 1; } 48%, 100% { opacity: 0; } }
  .s0-pill { animation: s0-pill var(--T) infinite both; }
  @keyframes s0-pill {
    0%, 12% { transform: translateY(-34px) scale(.7); opacity: 0; animation-timing-function: cubic-bezier(.34, 1.56, .64, 1); }
    24%, 92% { transform: none; opacity: 1; } 100% { transform: translateY(-10px); opacity: 0; }
  }
  .s0-no { animation: s0-no var(--T) infinite both; opacity: 0; }
  @keyframes s0-no { 0%, 44% { opacity: 1; transform: none; } 50%, 100% { opacity: 0; transform: scale(.3); } }
  .s0-cur { opacity: 0; animation: s0-cur var(--T) var(--io) infinite both; }
  @keyframes s0-cur {
    0%, 24% { transform: translate(236px, 128px); opacity: 0; } 28% { opacity: 1; transform: translate(236px, 128px); }
    40% { transform: translate(268px, 70px); opacity: 1; } 43% { transform: translate(268px, 70px) scale(.85); }
    46% { transform: translate(268px, 70px); opacity: 1; } 56%, 100% { transform: translate(276px, 96px); opacity: 0; }
  }
  .s0-tap { animation: s0-tap var(--T) var(--out) infinite both; }
  @keyframes s0-tap { 0%, 42% { opacity: 0; transform: scale(1); } 44% { opacity: .9; } 56%, 100% { opacity: 0; transform: scale(2.6); } }
  .s0-waves { animation: s0-waves var(--T) infinite both; }
  @keyframes s0-waves { 0%, 46% { opacity: 0; transform: scale(.6); } 54%, 92% { opacity: 1; transform: none; } 100% { opacity: 0; } }
  .s0-msg { animation: s0-msg var(--T) infinite both; }
  @keyframes s0-msg {
    0%, 66% { opacity: 0; transform: translateY(8px) scale(.8); animation-timing-function: cubic-bezier(.34, 1.56, .64, 1); }
    74%, 92% { opacity: 1; transform: none; } 100% { opacity: 0; }
  }
  .bubble { fill: color-mix(in srgb, var(--live) 22%, var(--surface)); stroke: color-mix(in srgb, var(--live) 45%, var(--line)); }

  /* ---- 1: copy here, paste there ---- */
  .s1-sel { fill: color-mix(in srgb, var(--live) 26%, transparent); transform-origin: 0 50%; animation: s1-sel var(--T) var(--out) infinite both; }
  @keyframes s1-sel { 0%, 4% { transform: scaleX(0); } 14%, 88% { transform: none; opacity: 1; } 100% { opacity: 0; } }
  .s1-copied { animation: s1-copied var(--T) infinite both; }
  @keyframes s1-copied {
    0%, 14% { opacity: 0; transform: scale(.6); animation-timing-function: cubic-bezier(.34, 1.56, .64, 1); }
    20%, 40% { opacity: 1; transform: none; } 46%, 100% { opacity: 0; }
  }
  .s1-clip { opacity: 0; animation: s1-clip var(--T) infinite both; }
  @keyframes s1-clip {
    0%, 20% { transform: none; opacity: 0; }
    24% { transform: translate(0, -4px) scale(1.08); opacity: 1; animation-timing-function: cubic-bezier(.3, 0, .7, .4); }
    34% { transform: translate(72px, -46px) scale(1.15) rotate(-6deg); opacity: 1; animation-timing-function: cubic-bezier(.3, .6, .4, 1); }
    46% { transform: translate(140px, 4px) scale(.9); opacity: 1; }
    52%, 100% { transform: translate(140px, 4px) scale(.6); opacity: 0; }
  }
  .s1-paste { transform-origin: 0 50%; animation: s1-paste var(--T) var(--out) infinite both; }
  @keyframes s1-paste { 0%, 46% { transform: scaleX(0); } 56%, 92% { transform: none; opacity: 1; } 100% { opacity: 0; } }
  .s1-caret { fill: var(--live); animation: s1-caret var(--T) steps(1) infinite both; }
  @keyframes s1-caret { 0%, 56% { opacity: 0; } 60%, 70%, 80%, 90% { opacity: 1; } 65%, 75%, 85%, 95% { opacity: 0; } }
  .doc { fill: var(--surface); stroke: color-mix(in srgb, var(--live) 60%, var(--line)); stroke-width: 1.4; }
  .fold { fill: none; stroke: color-mix(in srgb, var(--live) 60%, var(--line)); stroke-width: 1.4; stroke-linejoin: round; }
  .s1-file { animation: s1-file var(--T) infinite both; }
  @keyframes s1-file {
    0%, 58% { transform: translateY(-96px) rotate(-12deg); opacity: 0; animation-timing-function: cubic-bezier(.5, 0, .9, .5); }
    60% { opacity: 1; } 68% { transform: translateY(0) rotate(0); animation-timing-function: cubic-bezier(.34, 1.56, .64, 1); }
    71% { transform: translateY(-5px) scale(1.03); } 74%, 92% { transform: none; opacity: 1; } 100% { opacity: 0; }
  }
  .okbg { fill: var(--live); }
  .tick { fill: none; stroke: var(--accent-text); stroke-width: 1.8; stroke-linecap: round; stroke-linejoin: round; }
  .s1-ok { animation: s1-ok var(--T) infinite both; }
  @keyframes s1-ok { 0%, 74% { opacity: 0; transform: scale(.2); animation-timing-function: cubic-bezier(.34, 1.56, .64, 1); } 80%, 92% { opacity: 1; transform: none; } 100% { opacity: 0; } }

  /* ---- 2: never lose your phone ---- */
  .s2-phone { animation: s2-wig 1.5s linear infinite; }
  @keyframes s2-wig { 0%, 40%, 100% { transform: rotate(0); } 6%, 18%, 30% { transform: rotate(-4deg); } 12%, 24%, 36% { transform: rotate(4deg); } }
  .s2-glow { fill: color-mix(in srgb, var(--live) 26%, transparent); animation: s2-glow 1.5s var(--out) infinite; }
  @keyframes s2-glow { 0% { transform: scale(.8); opacity: .4; } 30% { transform: scale(1.15); opacity: 1; } 100% { transform: scale(.8); opacity: .4; } }
  .bell { fill: var(--live); }
  .trk { fill: none; stroke: var(--line); stroke-width: 5; }
  .lvl { fill: none; stroke: var(--live); stroke-width: 5; stroke-linecap: round; stroke-dasharray: 100; transform: rotate(-90deg); }
  .lvl.l0 { stroke-dashoffset: 28; animation: lv0 var(--T) var(--out) infinite both; }
  .lvl.l1 { stroke-dashoffset: 12; animation: lv1 var(--T) var(--out) infinite both; }
  .lvl.l2 { stroke-dashoffset: 46; stroke: var(--warn); animation: lv2 var(--T) var(--out) infinite both; }
  @keyframes lv0 { 0%, 8% { stroke-dashoffset: 100; } 38%, 100% { stroke-dashoffset: 28; } }
  @keyframes lv1 { 0%, 14% { stroke-dashoffset: 100; } 44%, 100% { stroke-dashoffset: 12; } }
  @keyframes lv2 { 0%, 20% { stroke-dashoffset: 100; } 50%, 100% { stroke-dashoffset: 46; } }
  .batt { animation: s2-batt var(--T) infinite both; }
  @keyframes s2-batt { 0%, 4% { opacity: 0; transform: scale(.7); animation-timing-function: cubic-bezier(.34, 1.56, .64, 1); } 14%, 94% { opacity: 1; transform: none; } 100% { opacity: 0; } }
  .pct { fill: var(--text); font-size: 10px; font-weight: 600; }
  .nm { fill: var(--muted); font-size: 9px; }
  .pinbg { fill: var(--live); }
  .where { fill: var(--text); font-size: 10px; font-weight: 500; }
  .s2-where { animation: s2-where var(--T) infinite both; }
  @keyframes s2-where { 0%, 52% { opacity: 0; transform: translateY(10px) scale(.85); animation-timing-function: cubic-bezier(.34, 1.56, .64, 1); } 62%, 94% { opacity: 1; transform: none; } 100% { opacity: 0; } }

  /* ---- 3: use one PC from another ---- */
  .ghost { fill: none; stroke: var(--line); stroke-width: 1.2; stroke-dasharray: 3 3; }
  .tbar { fill: color-mix(in srgb, var(--live) 30%, var(--raised)); }
  .link { fill: none; stroke: color-mix(in srgb, var(--live) 55%, transparent); stroke-width: 1.5; stroke-dasharray: 2 5; stroke-linecap: round; animation: dash 1.2s linear infinite; }
  @keyframes dash { to { stroke-dashoffset: -14; } }
  .s3-win {
    transform: translate(190px, 13px) scale(1.62, 1.555);
    animation: s3-win var(--T) infinite both;
  }
  @keyframes s3-win {
    0%, 6% { transform: none; }
    16% { transform: translate(0, -8px) scale(1.08); animation-timing-function: cubic-bezier(.65, 0, .35, 1); }
    40% { transform: translate(190px, 8px) scale(1.04); animation-timing-function: cubic-bezier(.2, .8, .2, 1); }
    48% { transform: translate(190px, 13px) scale(1); }
    56% { transform: translate(190px, 13px) scale(1); animation-timing-function: cubic-bezier(.34, 1.56, .64, 1); }
    68%, 92% { transform: translate(190px, 13px) scale(1.62, 1.555); opacity: 1; }
    100% { transform: translate(190px, 13px) scale(1.62, 1.555); opacity: 0; }
  }
  .s3-cur { opacity: 0; animation: s3-cur var(--T) var(--io) infinite both; }
  @keyframes s3-cur {
    0%, 68% { transform: translate(300px, 120px); opacity: 0; } 72% { opacity: 1; }
    82% { transform: translate(250px, 90px); opacity: 1; } 92% { transform: translate(272px, 108px); opacity: 1; } 100% { opacity: 0; transform: translate(272px, 108px); }
  }
  .s3-fps { animation: s3-fps var(--T) infinite both; }
  @keyframes s3-fps { 0%, 62% { opacity: 0; transform: scale(.4); animation-timing-function: cubic-bezier(.34, 1.56, .64, 1); } 70%, 94% { opacity: 1; transform: none; } 100% { opacity: 0; } }

  /* ---- 4: music & calls, quietly ---- */
  .faux { fill: var(--surface); stroke: var(--line); stroke-width: 1; opacity: .7; }
  .s4-bar { fill: var(--muted); opacity: 0; animation: s4-bar var(--T) infinite both; }
  @keyframes s4-bar { 0%, 12% { opacity: .9; transform: none; } 16%, 84% { opacity: 0; transform: scaleX(2); } 90%, 100% { opacity: .9; transform: none; } }
  .island { fill: #0b0b0e; stroke: color-mix(in srgb, var(--line) 70%, #000); stroke-width: 1; filter: drop-shadow(0 8px 14px rgb(0 0 0 / .35)); }
  .il { fill: #fafafa; opacity: .92; }
  .il.f { fill: #a1a1aa; opacity: 1; }
  .ilive { fill: #34d399; transform-origin: 0 50%; }
  .s4-isl { transform-origin: 50% 0; animation: s4-isl var(--T) infinite both; }
  @keyframes s4-isl {
    0%, 13% { transform: scale(.36, .12); opacity: 0; animation-timing-function: cubic-bezier(.34, 1.56, .64, 1); }
    15% { opacity: 1; } 26%, 82% { transform: none; opacity: 1; animation-timing-function: cubic-bezier(.65, 0, .35, 1); }
    90%, 100% { transform: scale(.36, .12); opacity: 0; }
  }
  .s4-music { animation: s4-music var(--T) infinite both; }
  @keyframes s4-music { 0%, 50% { opacity: 1; transform: none; } 54%, 100% { opacity: 0; transform: translateY(-4px); } }
  .s4-prog { animation: s4-prog var(--T) linear infinite both; transform: scaleX(.45); }
  @keyframes s4-prog { 0% { transform: scaleX(.15); } 100% { transform: scaleX(.7); } }
  .s4-call { opacity: 0; animation: s4-call var(--T) infinite both; }
  @keyframes s4-call { 0%, 52% { opacity: 0; transform: translateY(5px); } 57%, 100% { opacity: 1; transform: none; } }
  .s4-cur { opacity: 0; animation: s4-cur var(--T) var(--io) infinite both; }
  @keyframes s4-cur {
    0% { transform: translate(250px, 150px); opacity: 0; } 3% { opacity: 1; }
    12% { transform: translate(196px, 32px); opacity: 1; } 24% { transform: translate(196px, 36px); opacity: 1; }
    32%, 100% { transform: translate(215px, 120px); opacity: 0; }
  }
  .s4-call .ok { animation: s4-ok 1s var(--out) infinite; }
  @keyframes s4-ok { 0%, 100% { transform: none; } 50% { transform: scale(1.18); } }

  /* ---- 5: one tap for everything ---- */
  .mag { fill: none; stroke: var(--muted); stroke-width: 1.6; stroke-linecap: round; }
  .typed { fill: var(--text); font-size: 12px; font-weight: 500; }
  .s5-cover { fill: var(--surface); transform-origin: 100% 50%; animation: s5-type var(--T) steps(9, end) infinite both; transform: scaleX(0); }
  @keyframes s5-type { 0%, 3% { transform: scaleX(1); } 22%, 100% { transform: scaleX(0); } }
  .s5-caret { fill: var(--live); animation: s5-caret var(--T) steps(9, end) infinite both; transform: translateX(57px); }
  @keyframes s5-caret { 0%, 3% { transform: none; } 22%, 100% { transform: translateX(57px); } }
  .kbdbg { fill: var(--raised); stroke: var(--line); }
  .kbdtx { fill: var(--muted); font-size: 9px; font-weight: 600; }
  .tile { fill: var(--surface); stroke: var(--line); stroke-width: 1.4; }
  .moon { fill: var(--live); }
  .tilet { fill: var(--text); font-size: 12px; font-weight: 600; }
  .s5-tile { animation: s5-tile var(--T) infinite both; }
  @keyframes s5-tile {
    0%, 25% { transform: none; } 28% { transform: scale(.92); animation-timing-function: cubic-bezier(.34, 1.56, .64, 1); } 34%, 100% { transform: none; }
  }
  .s5-ring { fill: none; stroke: var(--live); stroke-width: 2.5; opacity: 0; animation: s5-ring var(--T) var(--out) infinite both; }
  @keyframes s5-ring { 0%, 27% { opacity: 0; transform: scale(.96); } 31% { opacity: 1; } 46%, 100% { opacity: 0; transform: scale(1.12); } }
  .rowbg { fill: var(--surface); stroke: var(--line); stroke-width: 1.2; }
  .glyph { fill: var(--muted); }
  .rown { fill: var(--text); font-size: 11px; font-weight: 500; }
  .stdot { fill: var(--live); }
  .stx { fill: var(--live); font-size: 10px; font-weight: 600; }
  .row { opacity: .5; animation: s5-row var(--T) infinite both; }
  .row.r1 { animation-delay: .4s; } .row.r2 { animation-delay: .8s; }
  @keyframes s5-row { 0%, 34% { opacity: 1; } 44%, 92% { opacity: .5; } 100% { opacity: 1; } }
  .row .st { animation: s5-st var(--T) infinite both; }
  .row.r1 .st { animation-delay: .4s; } .row.r2 .st { animation-delay: .8s; }
  @keyframes s5-st { 0%, 34% { opacity: 0; transform: translateX(-6px); animation-timing-function: cubic-bezier(.34, 1.56, .64, 1); } 40%, 94% { opacity: 1; transform: none; } 100% { opacity: 0; } }

  /* shared by the later scenes: lucide glyphs (colour = currentColor), round buttons, small chip text */
  .gl { color: var(--muted); }
  .gl2 { color: var(--live); }
  .gon { color: var(--accent-text); }
  .btnc { fill: var(--raised); stroke: var(--line); stroke-width: 1.2; }
  .chip2 { fill: var(--text); font-size: 8.5px; font-weight: 600; }
  .ncard { fill: var(--surface); stroke: var(--line); stroke-width: 1; }
  .mini { fill: color-mix(in srgb, var(--live) 8%, var(--raised)); stroke: var(--line); stroke-width: .8; }

  /* ---- 10: left something behind? ---- */
  .s10-home { fill: color-mix(in srgb, var(--live) 12%, transparent); stroke: color-mix(in srgb, var(--live) 40%, transparent); stroke-width: 1; stroke-dasharray: 3 3; }
  .s10-pin { color: var(--live); animation: s10-pin 1.6s var(--io) infinite alternate; }
  @keyframes s10-pin { from { transform: translateY(-3px); } to { transform: translateY(1px); } }
  .s10-dist { fill: none; stroke: var(--warn); stroke-width: 2; stroke-dasharray: 4 5; stroke-linecap: round; }
  .s10-clipr { transform-origin: 0 50%; animation: s10-clip var(--T) linear infinite both; }
  @keyframes s10-clip { 0%, 8% { transform: scaleX(0); } 48%, 100% { transform: none; } }
  .s10-dg { animation: s10-dg var(--T) infinite both; }
  @keyframes s10-dg { 0%, 94% { opacity: 1; } 100% { opacity: 0; } }
  .s10-m { fill: var(--muted); font-size: 9px; font-weight: 600; animation: s10-m var(--T) infinite both; }
  @keyframes s10-m { 0%, 40% { opacity: 0; } 48%, 94% { opacity: 1; } 100% { opacity: 0; } }
  .s10-ph { animation: s10-ph var(--T) linear infinite both; }
  @keyframes s10-ph {
    0% { transform: translateX(-136px); opacity: 0; } 4% { opacity: 1; } 8% { transform: translateX(-136px); }
    48%, 94% { transform: none; opacity: 1; } 100% { transform: none; opacity: 0; }
  }
  .s10-buzz { animation: s10-buzz var(--T) linear infinite both; }
  @keyframes s10-buzz {
    0%, 8% { transform: none; } 14%, 26%, 38% { transform: translateY(-3px); } 20%, 32%, 44%, 48%, 52% { transform: none; }
    54%, 58%, 62% { transform: rotate(-6deg); } 56%, 60% { transform: rotate(6deg); } 64%, 100% { transform: none; }
  }
  .s10-glow { fill: color-mix(in srgb, var(--live) 40%, transparent); animation: s10-glow var(--T) infinite both; }
  @keyframes s10-glow { 0%, 52% { opacity: 0; transform: scale(.5); } 56%, 94% { opacity: 1; transform: none; } 100% { opacity: 0; } }
  .alt { fill: var(--text); font-size: 10.5px; font-weight: 600; }
  .alts { fill: var(--muted); font-size: 8.5px; }
  .s10-alert { animation: s10-alert var(--T) infinite both; }
  @keyframes s10-alert {
    0%, 52% { opacity: 0; transform: translateY(-10px) scale(.9); animation-timing-function: cubic-bezier(.34, 1.56, .64, 1); }
    60%, 94% { opacity: 1; transform: none; } 100% { opacity: 0; }
  }

  /* ---- 11: your music, any device ---- */
  .s11-prog { fill: var(--live); transform-origin: 0 50%; transform: scaleX(.45); animation: s11-prog var(--T) linear infinite both; }
  @keyframes s11-prog { 0%, 18% { transform: scaleX(.15); } 100% { transform: scaleX(.55); } }
  .pp { fill: var(--accent-text); }
  .s11-play { opacity: 0; animation: s11-play var(--T) infinite both; }
  @keyframes s11-play { 0%, 17% { opacity: 1; } 19%, 94% { opacity: 0; } 100% { opacity: 1; } }
  .s11-pause { animation: s11-pause var(--T) infinite both; }
  @keyframes s11-pause { 0%, 17% { opacity: 0; } 19%, 94% { opacity: 1; } 100% { opacity: 0; } }
  .s11-tap { animation: s11-tap var(--T) var(--out) infinite both; }
  @keyframes s11-tap { 0%, 16% { opacity: 0; transform: scale(1); } 18% { opacity: .9; } 30%, 100% { opacity: 0; transform: scale(2.4); } }
  .s11-art { animation: s11-art var(--T) infinite both; }
  @keyframes s11-art { 0%, 19% { transform: scale(.84); animation-timing-function: cubic-bezier(.34, 1.56, .64, 1); } 28%, 94% { transform: none; } 100% { transform: scale(.84); } }
  .s11-eq { animation: s11-eq var(--T) infinite both; }
  @keyframes s11-eq { 0%, 20% { opacity: 0; } 26%, 94% { opacity: 1; } 100% { opacity: 0; } }
  .s11-vf { fill: var(--live); transform-origin: 0 50%; transform: scaleX(.8); animation: s11-vf var(--T) var(--io) infinite both; }
  @keyframes s11-vf { 0%, 56% { transform: scaleX(.4); } 72%, 92% { transform: scaleX(.8); } 100% { transform: scaleX(.4); } }
  .s11-kn { fill: var(--text); stroke: var(--bg); stroke-width: 1; animation: s11-kn var(--T) var(--io) infinite both; }
  @keyframes s11-kn { 0%, 56% { transform: translateX(-19.2px); } 72%, 92% { transform: none; } 100% { transform: translateX(-19.2px); } }
  .vpbg { fill: var(--raised); stroke: var(--line); stroke-width: 1; }
  .s11-vp { opacity: 0; animation: s11-vp var(--T) infinite both; }
  @keyframes s11-vp { 0%, 56% { opacity: 0; transform: translateX(3px); } 60%, 84% { opacity: 1; transform: none; } 90%, 100% { opacity: 0; } }
  .s11-vpf { fill: var(--live); transform-origin: 50% 100%; transform: scaleY(.8); animation: s11-vpf var(--T) var(--io) infinite both; }
  @keyframes s11-vpf { 0%, 56% { transform: scaleY(.4); } 72%, 100% { transform: scaleY(.8); } }
  .s11-out { animation: s11-out var(--T) infinite both; }
  @keyframes s11-out { 0%, 42% { transform: none; } 45% { transform: scale(1.06); } 50%, 100% { transform: none; } }
  .s11-oa { opacity: 0; animation: s11-oa var(--T) var(--io) infinite both; }
  @keyframes s11-oa { 0%, 42% { opacity: 1; transform: none; } 48%, 94% { opacity: 0; transform: translateY(-6px); } 100% { opacity: 1; transform: none; } }
  .s11-ob { animation: s11-ob var(--T) var(--io) infinite both; }
  @keyframes s11-ob { 0%, 42% { opacity: 0; transform: translateY(6px); } 48%, 94% { opacity: 1; transform: none; } 100% { opacity: 0; transform: translateY(6px); } }
  .s11-cur { opacity: 0; animation: s11-cur var(--T) var(--io) infinite both; }
  @keyframes s11-cur {
    0% { transform: translate(150px, 140px); opacity: 0; } 4% { transform: translate(146px, 136px); opacity: 1; }
    14% { transform: translate(80px, 118px); } 16% { transform: translate(80px, 118px) scale(.85); } 19% { transform: translate(80px, 118px); }
    52% { transform: translate(143px, 118px); } 56% { transform: translate(143px, 118px) scale(.85); }
    72% { transform: translate(162px, 118px) scale(.85); } 75% { transform: translate(162px, 118px); opacity: 1; }
    84%, 100% { transform: translate(172px, 134px); opacity: 0; }
  }

  /* ---- 14: connects any way it can ---- */
  .p14 { fill: none; stroke: var(--line); stroke-width: 1.5; stroke-dasharray: 2 5; stroke-linecap: round; }
  .p14on { fill: none; stroke: var(--live); stroke-width: 2; stroke-dasharray: 2 5; stroke-linecap: round; opacity: .55; }
  .p14on.o0 { animation: dash 1.2s linear infinite, s14-o0 var(--T) infinite both; }
  .p14on.o1 { animation: dash 1.2s linear infinite, s14-o1 var(--T) infinite both; }
  .p14on.o2 { animation: dash 1.2s linear infinite, s14-o2 var(--T) infinite both; }
  @keyframes s14-o0 { 0%, 2% { opacity: 0; } 6%, 24% { opacity: 1; } 28%, 78% { opacity: 0; } 82%, 96% { opacity: .55; } 100% { opacity: 0; } }
  @keyframes s14-o1 { 0%, 26% { opacity: 0; } 30%, 48% { opacity: 1; } 52%, 78% { opacity: 0; } 82%, 96% { opacity: .55; } 100% { opacity: 0; } }
  @keyframes s14-o2 { 0%, 52% { opacity: 0; } 56%, 76% { opacity: 1; } 82%, 96% { opacity: .55; } 100% { opacity: 0; } }
  .s14-pill { animation: s14-bump var(--T) infinite both; }
  .s14-pill.k1 { animation-delay: 1.14s; } .s14-pill.k2 { animation-delay: 2.28s; }
  @keyframes s14-bump { 0%, 4% { transform: none; } 9% { transform: scale(1.08); } 14%, 100% { transform: none; } }
  .s14-ck { animation-duration: var(--T); animation-iteration-count: infinite; animation-fill-mode: both; }
  .s14-ck.c0 { animation-name: s14-c0; } .s14-ck.c1 { animation-name: s14-c1; } .s14-ck.c2 { animation-name: s14-c2; }
  @keyframes s14-c0 { 0%, 18% { opacity: 0; transform: scale(.3); animation-timing-function: cubic-bezier(.34, 1.56, .64, 1); } 24%, 96% { opacity: 1; transform: none; } 100% { opacity: 0; } }
  @keyframes s14-c1 { 0%, 42% { opacity: 0; transform: scale(.3); animation-timing-function: cubic-bezier(.34, 1.56, .64, 1); } 48%, 96% { opacity: 1; transform: none; } 100% { opacity: 0; } }
  @keyframes s14-c2 { 0%, 68% { opacity: 0; transform: scale(.3); animation-timing-function: cubic-bezier(.34, 1.56, .64, 1); } 74%, 96% { opacity: 1; transform: none; } 100% { opacity: 0; } }
  .s14-lock { animation: s14-lock var(--T) infinite both; }
  @keyframes s14-lock {
    0%, 78% { opacity: 0; transform: translateY(6px) scale(.9); animation-timing-function: cubic-bezier(.34, 1.56, .64, 1); }
    85%, 96% { opacity: 1; transform: none; } 100% { opacity: 0; }
  }

  /* ---- phone_mirror: your phone on your PC (the phone's copy runs .15 s behind the PC's) ---- */
  .pm-ic.i0 { fill: color-mix(in srgb, var(--live) 55%, var(--raised)); }
  .pm-ic.i1 { fill: color-mix(in srgb, var(--warn) 55%, var(--raised)); }
  .pm-ic.i2 { fill: color-mix(in srgb, #6366f1 50%, var(--raised)); }
  .pm-bg { fill: var(--surface); }
  .phone_mirror-win { animation: phone_mirror-win var(--T) infinite both; }
  @keyframes phone_mirror-win {
    0%, 2% { opacity: 0; transform: scale(.86); animation-timing-function: cubic-bezier(.34, 1.56, .64, 1); }
    12%, 94% { opacity: 1; transform: none; } 100% { opacity: 0; }
  }
  .phone_mirror-open { transform-origin: 51% 17.5%; animation: phone_mirror-open var(--T) infinite both; }
  @keyframes phone_mirror-open {
    0%, 26% { opacity: 0; transform: scale(.2); animation-timing-function: cubic-bezier(.2, .8, .2, 1); }
    28% { opacity: 1; } 36%, 94% { opacity: 1; transform: none; } 100% { opacity: 0; transform: none; }
  }
  .phone_mirror-tap { animation: phone_mirror-tap var(--T) var(--out) infinite both; }
  @keyframes phone_mirror-tap { 0%, 22% { opacity: 0; transform: scale(1); } 24% { opacity: .9; } 36%, 100% { opacity: 0; transform: scale(2.4); } }
  .phone_mirror-ty { transform-origin: 0 50%; transform: scaleX(0); animation: phone_mirror-ty var(--T) steps(8, end) infinite both; }
  @keyframes phone_mirror-ty { 0%, 50% { transform: scaleX(0); opacity: 1; } 70%, 76% { transform: none; opacity: 1; } 78%, 100% { transform: none; opacity: 0; } }
  .phone_mirror-out { animation: phone_mirror-out var(--T) infinite both; }
  @keyframes phone_mirror-out {
    0%, 76% { opacity: 0; transform: translateY(6px) scale(.7); animation-timing-function: cubic-bezier(.34, 1.56, .64, 1); }
    84%, 94% { opacity: 1; transform: none; } 100% { opacity: 0; }
  }
  .phone_mirror-open.ph, .phone_mirror-tap.ph, .phone_mirror-ty.ph, .phone_mirror-out.ph { animation-delay: .15s; }
  .phone_mirror-cur { opacity: 0; animation: phone_mirror-cur var(--T) var(--io) infinite both; }
  @keyframes phone_mirror-cur {
    0%, 8% { transform: translate(196px, 140px); opacity: 0; } 11% { transform: translate(190px, 134px); opacity: 1; }
    22% { transform: translate(117px, 66px); } 24% { transform: translate(117px, 66px) scale(.85); } 27% { transform: translate(117px, 66px); }
    44% { transform: translate(117px, 133px); } 46% { transform: translate(117px, 133px) scale(.85); } 49% { transform: translate(117px, 133px); opacity: 1; }
    86% { transform: translate(117px, 133px); opacity: 1; } 94%, 100% { transform: translate(150px, 150px); opacity: 0; }
  }

  /* ---- meetings: never late for a meeting ---- */
  .meetings-ev { fill: color-mix(in srgb, var(--live) 26%, var(--surface)); stroke: var(--live); stroke-width: 1; }
  .meetings-evt { fill: var(--text); font-size: 6.5px; font-weight: 600; }
  .meetings-evs { fill: var(--muted); font-size: 6px; }
  .meetings-fly { opacity: 0; animation: meetings-fly var(--T) infinite both; }
  @keyframes meetings-fly {
    0%, 4% { opacity: 0; transform: none; } 7% { opacity: 1; transform: scale(1.08); animation-timing-function: cubic-bezier(.3, 0, .7, .4); }
    14% { transform: translate(-120px, -44px) scale(.9); animation-timing-function: cubic-bezier(.3, .6, .4, 1); }
    20% { opacity: 1; transform: translate(-247px, -34px) scale(.6); } 23%, 100% { opacity: 0; transform: translate(-247px, -34px) scale(.4); }
  }
  .meetings-isl { transform-origin: 50% 0; animation: meetings-isl var(--T) infinite both; }
  @keyframes meetings-isl {
    0%, 18% { transform: scale(.36, .12); opacity: 0; animation-timing-function: cubic-bezier(.34, 1.56, .64, 1); }
    20% { opacity: 1; } 30%, 62% { transform: none; opacity: 1; animation-timing-function: cubic-bezier(.65, 0, .35, 1); }
    70%, 100% { transform: scale(.36, .12); opacity: 0; }
  }
  .meetings-join { animation: meetings-join var(--T) infinite both; }
  @keyframes meetings-join { 0%, 32% { transform: none; } 36% { transform: scale(1.12); } 40% { transform: none; } 44% { transform: scale(1.12); } 48%, 100% { transform: none; } }
  .meetings-tap { animation: meetings-tap var(--T) var(--out) infinite both; }
  @keyframes meetings-tap { 0%, 53% { opacity: 0; transform: scale(1); } 55% { opacity: .9; } 67%, 100% { opacity: 0; transform: scale(2.2); } }
  .meetings-cur { opacity: 0; animation: meetings-cur var(--T) var(--io) infinite both; }
  @keyframes meetings-cur {
    0%, 40% { transform: translate(210px, 150px); opacity: 0; } 43% { opacity: 1; } 53% { transform: translate(202px, 61px); }
    55% { transform: translate(202px, 61px) scale(.85); } 58% { transform: translate(202px, 61px); opacity: 1; }
    68%, 100% { transform: translate(228px, 120px); opacity: 0; }
  }
  .meetings-call { opacity: 0; animation: meetings-call var(--T) infinite both; }
  @keyframes meetings-call {
    0%, 62% { opacity: 0; transform: scale(.85); animation-timing-function: cubic-bezier(.34, 1.56, .64, 1); }
    72%, 94% { opacity: 1; transform: none; } 100% { opacity: 0; }
  }

  /* ---- dev: built for developers (a dark terminal in both themes) ---- */
  .term { fill: #0b0b0e; stroke: color-mix(in srgb, var(--line) 70%, #000); stroke-width: 1.2; filter: drop-shadow(0 8px 14px rgb(0 0 0 / .3)); }
  .term-bar { fill: #1c1c22; }
  .term-ti { fill: #a1a1aa; font-size: 7.5px; font-weight: 500; }
  .term-tx { fill: #e4e4e7; font-size: 9px; }
  .term-pr { fill: #34d399; }
  .term-l { fill: #3f3f46; } .term-l.g { fill: #34d399; opacity: .8; } .term-l.w { fill: #71717a; }
  .term-ok { fill: #34d399; font-size: 9px; font-weight: 700; }
  .dev-type { fill: #0b0b0e; transform-origin: 100% 50%; transform: scaleX(0); animation: dev-type var(--T) steps(13, end) infinite both; }
  @keyframes dev-type { 0%, 1% { transform: scaleX(1); } 8%, 100% { transform: scaleX(0); } }
  .dev-cover { fill: #0b0b0e; transform-origin: 50% 100%; transform: scaleY(0); animation: dev-cover var(--T) steps(7, end) infinite both; }
  @keyframes dev-cover { 0%, 9% { transform: scaleY(1); } 50%, 100% { transform: scaleY(0); } }
  .dev-lines { animation: dev-lines var(--T) infinite both; }
  @keyframes dev-lines { 0%, 94% { opacity: 1; } 100% { opacity: 0; } }
  .dev-ok { animation: dev-ok var(--T) infinite both; }
  @keyframes dev-ok { 0%, 50% { opacity: 0; transform: translateX(-4px); } 54%, 94% { opacity: 1; transform: none; } 100% { opacity: 0; } }
  .dev-pulse { fill: var(--live); filter: drop-shadow(0 0 3px var(--live)); opacity: 0; animation: dev-pulse var(--T) var(--io) infinite both; }
  @keyframes dev-pulse {
    0%, 54% { transform: translate(234px, 110px); opacity: 0; } 56% { transform: translate(234px, 110px); opacity: 1; }
    63% { transform: translate(268px, 110px); opacity: 1; } 66%, 100% { transform: translate(268px, 110px) scale(3); opacity: 0; }
  }
  .dev-clock { fill: var(--muted); font-size: 13px; font-weight: 600; }
  .dev-nt { fill: var(--text); font-size: 7.5px; font-weight: 650; }
  .dev-note { animation: dev-note var(--T) infinite both; }
  @keyframes dev-note {
    0%, 62% { opacity: 0; transform: translateY(-10px) scale(.9); animation-timing-function: cubic-bezier(.34, 1.56, .64, 1); }
    70%, 94% { opacity: 1; transform: none; } 100% { opacity: 0; }
  }
  .dev-ph { animation: dev-ph var(--T) linear infinite both; }
  @keyframes dev-ph {
    0%, 64% { transform: none; } 66%, 70%, 74% { transform: rotate(-5deg); } 68%, 72% { transform: rotate(5deg); } 76%, 100% { transform: none; }
  }
  .dev-rips { opacity: 0; animation: dev-rips var(--T) infinite both; }
  @keyframes dev-rips { 0%, 64% { opacity: 0; } 68%, 86% { opacity: 1; } 92%, 100% { opacity: 0; } }
  .dev-chip { animation: dev-chip var(--T) infinite both; }
  @keyframes dev-chip {
    0%, 76% { opacity: 0; transform: translateY(6px) scale(.9); animation-timing-function: cubic-bezier(.34, 1.56, .64, 1); }
    84%, 94% { opacity: 1; transform: none; } 100% { opacity: 0; }
  }

  /* ---- audio: your phone, the PC's mic (first the mic flows in, then the PC's sound flows out) ---- */
  .audio-a { animation: audio-a var(--T) infinite both; }
  @keyframes audio-a { 0%, 2% { opacity: 0; } 8%, 46% { opacity: 1; } 52%, 100% { opacity: 0; } }
  .audio-b { animation: audio-b var(--T) infinite both; }
  @keyframes audio-b { 0%, 48% { opacity: 0; } 54%, 94% { opacity: 1; } 100% { opacity: 0; } }
  .audio-pk { fill: var(--live); filter: drop-shadow(0 0 2px var(--live)); transform: translate(104px, 96px); animation: audio-pa .9s linear infinite; }
  .audio-pk.b { transform: translate(281px, 96px); animation-name: audio-pb; }
  .audio-pk.k1 { animation-delay: -.3s; } .audio-pk.k2 { animation-delay: -.6s; }
  @keyframes audio-pa { from { transform: translate(84px, 96px); opacity: 0; } 15%, 85% { opacity: 1; } to { transform: translate(124px, 96px); opacity: 0; } }
  @keyframes audio-pb { from { transform: translate(268px, 96px); opacity: 0; } 15%, 85% { opacity: 1; } to { transform: translate(294px, 96px); opacity: 0; } }
  .audio-hl { fill: none; stroke: var(--live); stroke-width: 1.5; }

  /* ---- last: the feature wall (HTML chips: pop in once, staggered over ~40 % of a loop, then breathe) ---- */
  .wallart { display: grid; align-content: center; container-type: inline-size; }
  .wall {
    position: relative; list-style: none; margin: 0; padding: 4px 2px; display: grid; gap: 4px 6px;
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  /* wider than the flyout: 3 columns (on a 6-track grid so a last lone chip sits centred) */
  @container (min-width: 470px) {
    .wall { grid-template-columns: repeat(6, minmax(0, 1fr)); }
    .feat { grid-column: span 2; }
    .feat:last-child:nth-child(3n + 1) { grid-column: 3 / span 2; }
  }
  .feat {
    position: relative; display: flex; align-items: center; gap: 7px; min-width: 0; height: 22px; padding: 0 9px 0 2px;
    border-radius: 999px; border: 1px solid var(--line); background: color-mix(in srgb, var(--surface) 90%, transparent);
    color: var(--text); font-size: 11.5px; font-weight: 500; line-height: 1;
    animation: w-pop .5s cubic-bezier(.34, 1.56, .64, 1) both; animation-delay: calc(var(--k) * .11s);
  }
  .feat::after {
    content: ''; position: absolute; inset: -1px; border-radius: inherit; pointer-events: none; opacity: 0;
    border: 1px solid color-mix(in srgb, var(--live) 50%, transparent);
    animation: w-glow 3.2s ease-in-out infinite alternate; animation-delay: calc(var(--k) * -.41s);
  }
  .fi {
    flex: none; display: grid; place-items: center; width: 17px; height: 17px; border-radius: 50%; color: var(--live);
    background: color-mix(in srgb, var(--live) 16%, transparent);
    animation: w-breathe 2.8s ease-in-out infinite alternate; animation-delay: calc(var(--k) * -.37s);
  }
  .fl { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .fk {
    flex: none; margin-right: -5px; padding: 2px 5px; border: 1px solid var(--line); border-radius: 6px; background: var(--raised);
    color: var(--muted); font: 600 9.5px/1 var(--font);
  }
  @keyframes w-pop { from { opacity: 0; transform: translateY(8px) scale(.8); } }
  @keyframes w-breathe { from { transform: scale(.92); } to { transform: scale(1.08); } }
  @keyframes w-glow { to { opacity: .8; } }

  /* reduced motion: the key frame, nothing moves */
  .still *, .still :global(*) { animation: none !important; }
  .still .feat::after { animation: none; }
  .still .s0-tap, .still .s0-cur, .still .s1-clip, .still .s3-cur, .still .s4-cur, .still .s4-call, .still .tap { opacity: 0; }
  .still .rip { opacity: .35; transform: scale(1.3); }
  .still .rip.r2 { opacity: .15; transform: scale(1.7); }
  .still .rip.r3 { display: none; }
  .still .s0-no { opacity: 0; }
  .still .s4-bar { opacity: 0; }
  .still .s5-cover { transform: scaleX(0); }
</style>
