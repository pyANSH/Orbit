// SPDX-License-Identifier: GPL-3.0-or-later
import { describe, expect, it } from 'vitest';
import { add, arrange, change, columns, fill, forStorage, hit, layout, limits, looks, move, place, readBoard, remove,
  resize, settle, snapped, starter, step, tidy, undo, update, widths, type Board, type Columns, type History, type Spot } from '../src/lib/board';
import { widget, widgets } from '../src/lib/widgets';

function valid(b: Board, cols: Columns, list = arrange(b,cols,8)) {
  expect(list.map(p => p.id).sort()).toEqual(b.items.map(i => i.id).sort());
  // The stress test checks thousands of spots. Build assertion messages only on failure.
  const items = new Map(b.items.map(i => [i.id,i]));
  for (const p of list) {
    const it = items.get(p.id)!;
    const m = limits(it.type,cols);
    if (!widget(it.type).styles.includes(it.style)) throw new Error("Unknown style for " + p.id);
    if (![p.x,p.y,p.w,p.h].every(Number.isSafeInteger) || p.x < 0 || p.y < 0 || p.x+p.w > cols ||
        p.w !== snapped(p.w,m.minW,m.maxW) || p.x%(p.w < 4 ? 2 : 4) || p.h < m.minH || p.h > m.maxH)
      throw new Error("Invalid spot at " + cols + " columns " + JSON.stringify(p));
    const other = list.find(q => q !== p && hit(q,p));
    if (other) throw new Error(p.id + " overlaps " + other.id + " at " + cols + " columns");
  }
}
const rect = (id: string,x: number,y: number,w = 2,h = 2): Spot => ({id,x,y,w,h});

describe('arranging the Board', () => {
  it('uses the number of card columns that fits the window', () => {
    expect([320,639,640,999,1000,1439,1440,1879,1880,8000].map(columns)).toEqual([4,4,8,8,12,12,16,16,20,20]);
  });
  it('leads Hub with this computer, the phone and the other computer, side by side while they fit', () => {
    for (const c of widths) {
      const list = arrange(layout(),c,7), at = (id: string) => list.find(p => p.id === id)!;
      ['pc','phone','lap'].forEach((id,i) => expect(at(id)).toMatchObject({x:i*4%c,y:Math.floor(i*4/c)*2,w:4,h:2}));
    }
  });
  it('shows only the cards that have a use, and lets a picture fill the rest of its column', () => {
    const b = starter(layout(),id => ['pc','lap','phone','play','pho','acc','qk','clp','jot','cod'].includes(id));
    expect(b.auto).toBeUndefined();
    expect(b.items).toHaveLength(10);
    for (const c of widths) for (const rows of [4,8,14]) valid(b,c,arrange(b,c,rows));
  });
  it('fits every starting look in six or eight rows without saving it', () => {
    for (const look of looks) for (const c of widths) {
      const b = layout(look);
      valid(b,c);
      valid(b,c,arrange(b,c,6));
      expect(b.spots).toEqual({});
    }
  });
  it('retains implicit positions for every layout alongside an unknown widget', () => {
    const raw = {v:2,items:[{type:'future',id:'later'}],spots:{12:[rect('later',0,60)]}};
    for (const look of looks) {
      const chosen = layout(look);
      const saved = forStorage(chosen,raw);
      expect(saved.spots[12]).toContainEqual(rect('later',0,60));
      expect(arrange(readBoard(saved),12,8)).toEqual(arrange(chosen,12,8));
    }
  });
  it('keeps future widgets and their positions through an edit without rendering them', () => {
    const future = {id:'later',type:'v2',style:'compact',config:{text:'keep me'}};
    const b = layout('console');
    const raw = {...b, items:[...b.items,future],spots:{4:[rect('later',0,2)],12:[rect('later',8,0)]}};
    const read = readBoard(raw);
    expect(read.items).toEqual(b.items);
    const saved = forStorage(remove(read,'ask'),raw);
    expect(saved.items).toContainEqual(future);
    expect(saved.items.some(i=>i.id==='ask')).toBe(false);
    expect(saved.spots[4]).toContainEqual(rect('later',0,2));
    expect(saved.spots[12]).toContainEqual(rect('later',8,0));
  });
  it('places in reading order and compacts around the dragged widget without moving its source', () => {
    const list = [rect('a',0,0),rect('b',2,0,2,1),rect('c',0,2,4,2)];
    expect(place(list,rect('d',0,0,2,1),4)).toEqual(rect('d',2,1,2,1));
    const next = move(list,'c',100,0,4);
    expect(next[2]).toEqual(rect('c',0,0,4,2));
    expect(next.map(p => p.y)).toEqual([2,2,0]);
    expect(list.map(p => p.y)).toEqual([0,0,2]);
    expect(move(list,'c',-1,1e9,4)[2].y).toBe(2);
    expect(settle(next)).toEqual(next);
  });
  it('gives only a picture at the foot of its column one more row', () => {
    const b = layout();
    expect(fill([rect('pc',0,0,4),rect('pho',4,0,4)],b.items,12,10)).toEqual([rect('pc',0,0,4),rect('pho',4,0,4,3)]);
    expect(fill([rect('pho',0,0,4),rect('pc',0,2,4)],b.items,12,10)[0].h).toBe(2);
  });
  it('swaps vertical neighbours with arrows, keeps a grip in the window and widens to the left from the size menu', () => {
    const list = [rect('pc',4,0,4),rect('ask',4,2,4,3)];
    expect(step(list,'pc',0,1,8).map(p => p.y)).toEqual([3,0]);
    expect(step(list,'ask',0,-1,8).map(p => p.y)).toEqual([3,0]);
    expect(step(list,'pc',-1,0,8)[0].x).toBe(0);
    expect(resize(list,layout().items[0],20,0,8)[0]).toEqual(rect('pc',4,0,4,1));
    expect(resize(list,layout().items[0],20,99,8,true)[0]).toEqual(rect('pc',0,0,8,4));
  });
  it('snaps every card to half a column or whole ones', () => {
    expect([1,2,3,5,6,7,11,19].map(w => snapped(w,2,20))).toEqual([2,2,2,4,4,8,12,20]);
    expect(move([rect('pc',0,0,4)],'pc',3,0,12)[0].x).toBe(4);
    expect(move([rect('clock',0,0,2)],'clock',3,0,12)[0].x).toBe(4);
  });
  it('preserves hand placement across resizes, add, remove, tidy and undo', () => {
    let b = layout('overview');
    b = update(b,12,move(arrange(b,12,8),'now',3,2,12));
    const desktop = structuredClone(b.spots[12]);
    b = update(b,4,arrange(b,4,12));
    const more = add(b,'device',4,8,'desk',{x:5,y:2});
    expect(more.spots[12]!.slice(0,-1)).toEqual(desktop);
    expect(arrange(b,12,30)).toEqual(desktop);
    const less = remove(more,'ask');
    for (const c of widths) valid(less,c);
    expect(tidy(less,8,7).spots[12]).toEqual(less.spots[12]);
    expect(undo(change({current:b,past:[]},more)).current).toEqual(b);
    expect(b.spots[12]).toEqual(desktop);
  });
  it('bounds undo at forty complete snapshots', () => {
    let h: History = {current:layout(),past:[]};
    for (let n = 0; n < 44; n++) h = change(h,layout(looks[n%looks.length]));
    expect(h.past.length).toBe(40);
    for (let n = 0; n < 40; n++) h = undo(h);
    expect(h.current.look).toBe(looks[3]);
    expect(undo(h)).toBe(h);
  });
  it('survives repeated resize, collision and removal of every widget kind at each width', () => {
    for (const c of widths) {
      let b = layout();
      for (const [n,w] of widgets.entries()) {
        b = add(b,w.id,c,8,undefined,{x:n*2,y:n%3});
        const i = b.items.at(-1)!;
        b = update(b,c,resize(b.spots[c]!,i,n+2,n+1,c));
        b = update(b,c,move(b.spots[c]!,i.id,-20,n%4,c));
        valid(b,c);
      }
      for (const it of b.items) { b = remove(b,it.id); valid(b,c); }
      expect(readBoard(b).items).toHaveLength(0);
    }
  });
});

describe('saved Board', () => {
  it('loads the remaining widgets of a board with a retired wallpaper', () => {
    const saved = layout();
    const expected = [...saved.items];
    saved.items.push({id:'retired',type:'wall',style:'photo'});
    expect(readBoard(saved).items).toEqual(expected);
    expect(widgets).toHaveLength(42);
  });
  it('goes on following the devices after Hub is chosen again', () => {
    expect(readBoard(JSON.stringify(layout()))).toEqual(layout());
    expect(layout().auto).toBe(true);
    expect(layout('focus').auto).toBeUndefined();
  });
  it('keeps the cards of an earlier board in their order, at sizes this one has', () => {
    const old = {v:1,look:'hub',items:[{id:'pc',type:'device',style:'cards',option:'@self'},{id:'ask',type:'ask',style:'cards'},{id:'clp',type:'clips',style:'default'},{id:'x-1',type:'hogs',style:'default'}],
      spots:{12:[rect('pc',5,3,5,3),rect('ask',0,0),rect('clp',0,3,3,4),rect('x-1',0,1,7,1)]}};
    const b = readBoard(old);
    expect(b.v).toBe(2);
    expect(b.items.map(i => i.id)).toEqual(['x-1','clp','pc']);
    expect(b.spots).toEqual({});
    for (const c of widths) valid(b,c);
  });
  it('defaults corrupted storage and unsupported versions to Hub', () => {
    for (const bad of [null,0,'{','null',[],{}, {v:1,look:'constructor',items:[]},{v:3,look:'hub',items:[]},
      {v:1,look:'hub',items:[null,'xx',{type:'unknown',id:'a'}]}]) expect(readBoard(bad)).toEqual(layout());
  });
  it('drops unknown types and prototype keys, deduplicates ids and normalises styles', () => {
    const b = readBoard({v:2,look:'hub',items:['toString','constructor','__proto__','x','x'].map(id => ({type:'devices',id,style:'made-up',option:'constructor'})).concat([{type:'__proto__',id:'new',style:'a',option:'b'}])});
    expect(b.items).toEqual([{id:'x',type:'devices',style:'groups'}]);
  });
  it('repairs overlaps and non-integral, negative, huge and out-of-grid positions while keeping valid ones', () => {
    const {auto:_,...b} = layout();
    const bad = [rect('pc',0,0),rect('ask',0,0),rect('play',0,-3),rect('lap',9,0),rect('phone',2,1e12),
      rect('qk',0,0,1e18),rect('bat',NaN,2),rect('rou',1.5,2),rect('all',0,3,2,-2)];
    const read = readBoard({...b,spots:{4:bad,8:[null,{}],12:'no',13:bad}});
    expect(read.spots[4]?.[0]).toEqual(bad[0]);
    expect(Object.keys(read.spots)).toEqual(['4','8']);
    for (const c of widths) valid(read,c);
    expect(readBoard(JSON.stringify(read))).toEqual(read);
  });
});
