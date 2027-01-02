<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // The same proportions and bottom edge as Kit/DeviceArt.swift, in a 1000 × 625 box.
  import { drawing, lookImage, shownForm } from '../../lib/devicelook';
  import { isAcc, kindIcon } from '../../lib/devices';
  import { FORMS } from '../../lib/pclook';
  import type { Device } from '../../lib/types';
  import Icon from '../Icon.svelte';

  let { d, tight = false }: { d: Device; tight?: boolean } = $props(); // tight: a phone without the empty space beside it
  const key = $props.id();
  const paint = (name: string) => 'url(#' + key + name + ')';
  const chosen = $derived(lookImage(d,'picture'));
  const accessory = $derived(shownForm(d));
  const form = $derived(isAcc(d) ? '' : d.look?.form && Object.hasOwn(FORMS,d.look.form) ? d.look.form :
    d.kind === 'pc' || d.kind === 'desktop' ? 'tower' : d.kind);
  const finish = $derived(d.look?.finish || (['darwin','mac','macos'].includes(d.os || '') ? 'silver' : 'graphite'));
  const on = $derived(!!d.online && !d.off && d.connected !== false);
  // A phone is often out of reach in a pocket. That says nothing about its screen, so it keeps its wallpaper.
  const mobile = $derived(form === 'phone' || form === 'tablet');
  const wall = $derived((on || mobile) && lookImage(d,'wallpaper'));
  let broken = $state(''), cutout = $state('');

  // The agent re-encodes transparent pictures as PNG. Test the actual pixels of
  // a small copy so the same image request also works in an ordinary <img>.
  function classify(img: HTMLImageElement) {
    const sample = document.createElement('canvas');
    sample.width = sample.height = 48;
    const ctx = sample.getContext('2d');
    if (!ctx) return;
    ctx.drawImage(img,0,0,48,48);
    const px = ctx.getImageData(0,0,48,48).data;
    for (let i=3; i<px.length; i+=4) if (px[i]<255) { cutout = chosen; break; }
  }
</script>

<span class="picture" class:off={!on} data-ring={d.id} aria-hidden="true">
  {#if chosen && broken !== chosen}
    {#key chosen}
      <img class:photo={cutout !== chosen} src={chosen} alt="" draggable="false"
        onload={e=>classify(e.currentTarget as HTMLImageElement)} onerror={()=>broken=chosen}/>
    {/key}
  {:else if accessory}
    <img src={drawing(accessory)} alt="" draggable="false"/>
  {:else if form && (Object.hasOwn(FORMS,form) || form==='phone' || form==='tablet')}
    <svg viewBox={tight && form==='phone' ? '350 28 300 606' : '0 0 1000 634'} class:away={!on && !!wall} class:silver={finish==='silver'} class:black={finish==='black'} data-form={form}>
      <defs>
        <linearGradient id={key+'metal'} x2="0" y2="1">
          <stop stop-color="var(--lit)"/><stop offset=".5" stop-color="var(--mid)"/><stop offset="1" stop-color="var(--shade)"/>
        </linearGradient>
        <linearGradient id={key+'stand'}>
          <stop stop-color="var(--shade)"/><stop offset=".32" stop-color="var(--lit)"/><stop offset=".7" stop-color="var(--mid)"/><stop offset="1" stop-color="var(--shade)"/>
        </linearGradient>
        <linearGradient id={key+'blank'} x2="0" y2="1"><stop stop-color="#6b6b6b"/><stop offset="1" stop-color="#3d3d3d"/></linearGradient>
        <linearGradient id={key+'light'} x1="1" x2="0" y2="1">
          <stop stop-color="white" stop-opacity=".11"/><stop offset=".42" stop-color="white" stop-opacity=".02"/><stop offset=".421" stop-opacity="0"/>
        </linearGradient>
      </defs>

      {#snippet screen(x:number,y:number,w:number,h:number,r:number,b:number)}
        <rect {x} {y} width={w} height={h} rx={r} fill="#090909" stroke="var(--edge-ink)" stroke-width="4"/>
        <clipPath id={key+'clip'}><rect x={x+b} y={y+b} width={w-2*b} height={h-2*b} rx={Math.max(1,r-b)}/></clipPath>
        <g clip-path={paint('clip')}>
          <rect {x} {y} width={w} height={h} fill={on||wall?paint('blank'):'#080808'}/>
          {#if wall}<image href={wall} x={x+b} y={y+b} width={w-2*b} height={h-2*b} preserveAspectRatio="xMidYMid slice"/>{/if}
          <rect {x} {y} width={w} height={h} fill={paint('light')}/>
        </g>
      {/snippet}
      {#snippet box(x:number,w:number,h:number)}
        <g transform={'translate('+x+' '+(625-h)+')'}>
          <rect width={w} height={h} rx={h*.22} fill={paint('metal')} stroke="var(--edge-ink)" stroke-width="3"/>
          {#each [.13,.21] as left}<rect x={left*w} y={h*.365} width={h*.07} height={h*.27} rx="6" fill="var(--ink)"/>{/each}
          <circle cx={w*.85} cy={h/2} r={h*.045} fill="white" opacity={on?1:.18}/>
        </g>
      {/snippet}

      {#if form==='phone'}
        {@render screen(359,37,282,588,55,10)}
      {:else if form==='tablet'}
        {@render screen(140,87,720,538,40,22)}
      {:else if form==='server'}
        {@render box(190,620,213)}
      {:else if form==='laptop'}
        {@render screen(110,91,780,503,26,12)}
        <path d="M15 594H985Q985 625 957 625H43Q15 625 15 594" fill={paint('metal')}/>
        <path d="M435 594h130v4q0 9-9 9H444q-9 0-9-9Z" fill="var(--shade)"/>
      {:else if form==='gamingLaptop'}
        <path d="M376 33L400 17H600L624 33" fill="#191919" stroke="var(--edge-ink)" stroke-width="3"/>
        {@render screen(130,30,740,463,10,14)}
        <rect x="133" y="445" width="734" height="46" fill="#171717"/>
        <circle cx="500" cy="30" r="7" fill="black" stroke="#818181" stroke-width="2"/>
        {#each [188,746] as x}<rect {x} y="469" width="66" height="29" rx="2" fill={paint('metal')}/>{/each}
        <path d="M130 497H870L977 595H23Z" fill={paint('stand')} stroke="var(--edge-ink)" stroke-width="3"/>
        {#each [0,1,2,3,4,5] as row}
          {@const width=730+row*15}
          <path d={'M'+(500-width/2)+' '+(514+row*7)+'h'+width} stroke="#171717" stroke-width="6" stroke-dasharray={(width/19-2)+' 2'}/>
        {/each}
        <path d="M246 557H557L562 590H223Z" fill="#0002" stroke="#0007" stroke-width="2"/>
        <path d="M25 603H975L940 620H60Z" fill="var(--shade)"/>
        <rect x="23" y="594" width="954" height="12" rx="4" fill={paint('metal')}/>
      {:else}
        {@const all=form==='allInOne'}
        {@const w=all?800:form==='mini'?760:720}
        {@const x=all?100:25}
        <rect x={x+w*.425} y="509" width={w*.15} height="100" fill={paint('stand')}/>
        <rect x={x+w*.33} y="609" width={w*.34} height="16" rx="6" fill={paint('metal')}/>
        {@render screen(x,(all?499:544)-w/1.68,w,w/1.68,w*.022,w*(all ? .013 : .011))}
        {#if all}
          <path d="M100 481H900V527Q900 544 883 544H117Q100 544 100 527Z" fill={paint('metal')}/>
        {:else if form==='mini'}
          {@render box(715,260,72)}
        {:else}
          <rect x="780" y="163" width="200" height="460" rx="18" fill={paint('metal')} stroke="var(--edge-ink)" stroke-width="4"/>
          <rect x="814" y="202" width="40" height="7" rx="3" fill="var(--ink)"/>
          <circle cx="939" cy="206" r="7.5" fill="white" opacity={on?1:.18}/>
          {#each Array(13) as _,i}<rect x="814" y={255+i*16} width="132" height="6.5" rx="3" opacity=".75" fill="var(--ink)"/>{/each}
        {/if}
      {/if}
    </svg>
  {:else}
    <Icon name={kindIcon(d)} size={44}/>
  {/if}
</span>
<style>
  .picture {display:grid;place-items:center;flex:1;width:100%;height:100%;min-height:0;min-width:0;grid-template: minmax(0,1fr) / minmax(0,1fr);}
  svg,img {display:block;width:100%;height:100%;object-fit:contain;}
  img.photo {object-fit:cover;max-width:100%;border-radius:14px;}
  .off img {opacity:.6;filter:grayscale(1);}
  .away {opacity:.65;}
  svg {--lit:#8c8c8c;--mid:#666;--shade:#474747;--edge-ink:#9e9e9e;--ink:#0a0a0a;}
  .silver {--lit:#ededed;--mid:#ccc;--shade:#a3a3a3;--edge-ink:#8c8c8c;--ink:#383838;}
  .black {--lit:#4d4d4d;--mid:#303030;--shade:#1c1c1c;--edge-ink:#6b6b6b;}
</style>
