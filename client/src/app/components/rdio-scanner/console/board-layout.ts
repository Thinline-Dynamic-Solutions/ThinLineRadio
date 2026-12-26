/*
 * *****************************************************************************
 * Copyright (C) 2025 Thinline Dynamic Solutions
 *
 * Licensed under the GNU GPL v3 (or later). See LICENSE.
 *
 * Board layout: where each tile sits on a 12-column grid. Twelve rows fill the
 * screen; a taller board scrolls. Every function returns a new layout in which
 * no two tiles overlap, and leaves the one passed in alone.
 * ****************************************************************************
 */

/** Board tiles by name. */
export type BoardTile = 'incidents' | 'map' | 'alerts' | 'transcripts' | 'archive' | 'stats';

export interface Rect { x: number; y: number; w: number; h: number; }
export interface PlacedTile extends Rect { id: BoardTile; }

/** What is stored for a user. Tiles in neither list are new to them and get added. */
export interface SavedLayout {
    v: 1;
    tiles: PlacedTile[];
    hidden: BoardTile[];
}

export const COLS = 12;
export const ROWS = 12;
export const MIN_W = 3;
export const MIN_H = 3;
/** Furthest down a stored layout can reach. */
const MAX_ROWS = 48;

export const BOARD_TILES: readonly BoardTile[] = ['incidents', 'map', 'alerts', 'transcripts', 'archive', 'stats'];

const DEFAULT_LAYOUT: readonly PlacedTile[] = [
    { id: 'incidents', x: 0, y: 0, w: 4, h: 6 },
    { id: 'map', x: 4, y: 0, w: 8, h: 6 },
    { id: 'alerts', x: 0, y: 6, w: 4, h: 6 },
    { id: 'transcripts', x: 4, y: 6, w: 4, h: 6 },
    { id: 'stats', x: 8, y: 6, w: 4, h: 6 },
];

const right = (r: Rect) => r.x + r.w;
const bottom = (r: Rect) => r.y + r.h;
const clamp = (n: number, min: number, max: number) => Math.max(min, Math.min(max, n));
const overlaps = (a: Rect, b: Rect) => a.x < right(b) && b.x < right(a) && a.y < bottom(b) && b.y < bottom(a);
const sharesRows = (a: Rect, b: Rect) => a.y < bottom(b) && b.y < bottom(a);
const sharesCols = (a: Rect, b: Rect) => a.x < right(b) && b.x < right(a);
const isFree = (r: Rect, tiles: readonly Rect[]) => !tiles.some((t) => overlaps(r, t));
const place = (t: PlacedTile, r: Rect): PlacedTile => ({ id: t.id, x: r.x, y: r.y, w: r.w, h: r.h });

/** Tiles in reading order: top to bottom, then left to right. */
export function readingOrder(tiles: readonly PlacedTile[]): PlacedTile[] {
    return [...tiles].sort((a, b) => a.y - b.y || a.x - b.x);
}

export function layoutRows(tiles: readonly Rect[]): number {
    return Math.max(ROWS, ...tiles.map(bottom));
}

/** Check a layout read from storage; undefined when it isn't one. */
export function parseLayout(raw: unknown): SavedLayout | undefined {
    const saved = raw as Partial<SavedLayout> | null | undefined;
    if (!saved || saved.v !== 1 || !Array.isArray(saved.tiles)) return undefined;
    const known = (id: unknown): id is BoardTile => BOARD_TILES.includes(id as BoardTile);
    const seen = new Set<BoardTile>();
    const tiles: PlacedTile[] = [];
    for (const t of saved.tiles) {
        if (!t || !known(t.id) || seen.has(t.id) || ![t.x, t.y, t.w, t.h].every(Number.isInteger)) continue;
        seen.add(t.id);
        const w = clamp(t.w, MIN_W, COLS);
        const h = clamp(t.h, MIN_H, MAX_ROWS);
        tiles.push({ id: t.id, x: clamp(t.x, 0, COLS - w), y: clamp(t.y, 0, MAX_ROWS), w, h });
    }
    const hidden = (Array.isArray(saved.hidden) ? saved.hidden : []).filter((id) => known(id) && !seen.has(id));
    return { v: 1, tiles, hidden };
}

/** The board to show: the saved (or standard) layout fitted to the tiles this user has. */
export function resolveLayout(saved: SavedLayout | undefined, available: readonly BoardTile[]): PlacedTile[] {
    let tiles: PlacedTile[] = [];
    const waiting: BoardTile[] = [];
    for (const t of saved?.tiles ?? DEFAULT_LAYOUT) {
        if (isFree(t, tiles)) tiles.push({ ...t });
        else waiting.push(t.id);
    }
    for (const t of [...tiles]) {
        if (!available.includes(t.id)) tiles = removeTile(tiles, t.id);
    }
    for (const id of available) {
        const known = tiles.some((t) => t.id === id) || saved?.hidden.includes(id);
        if (waiting.includes(id) || !known) tiles = addTile(tiles, id);
    }
    return tiles;
}

/** Take a tile off; the neighbours along one side grow into its space when they line up with it. */
export function removeTile(tiles: readonly PlacedTile[], id: BoardTile): PlacedTile[] {
    const gone = tiles.find((t) => t.id === id);
    if (!gone) return [...tiles];
    const rest = tiles.filter((t) => t.id !== id);

    const sides: Array<{ next: (t: Rect) => boolean; along: 'x' | 'y'; grow: (t: PlacedTile) => PlacedTile }> = [
        { next: (t) => right(t) === gone.x && sharesRows(t, gone), along: 'y', grow: (t) => ({ ...t, w: t.w + gone.w }) },
        { next: (t) => t.x === right(gone) && sharesRows(t, gone), along: 'y', grow: (t) => ({ ...t, x: gone.x, w: t.w + gone.w }) },
        { next: (t) => bottom(t) === gone.y && sharesCols(t, gone), along: 'x', grow: (t) => ({ ...t, h: t.h + gone.h }) },
        { next: (t) => t.y === bottom(gone) && sharesCols(t, gone), along: 'x', grow: (t) => ({ ...t, y: gone.y, h: t.h + gone.h }) },
    ];
    for (const side of sides) {
        const size = side.along === 'x' ? 'w' : 'h';
        const beside = rest.filter(side.next);
        const inside = beside.every((t) => t[side.along] >= gone[side.along] && t[side.along] + t[size] <= gone[side.along] + gone[size]);
        const covered = beside.reduce((sum, t) => sum + t[size], 0);
        if (beside.length && inside && covered === gone[size]) {
            return closeRows(rest.map((t) => (beside.includes(t) ? side.grow(t) : t)));
        }
    }
    return closeRows(rest);
}

/** Put a tile on: in the largest open space, or in half of the largest tile, or below everything. */
export function addTile(tiles: readonly PlacedTile[], id: BoardTile): PlacedTile[] {
    if (tiles.some((t) => t.id === id)) return [...tiles];

    const space = largestSpace(tiles);
    if (space) return [...tiles, { id, ...space }];

    const bySize = [...tiles].sort((a, b) => b.w * b.h - a.w * a.h);
    for (const t of bySize) {
        const wide = t.w >= MIN_W * 2;
        const tall = t.h >= MIN_H * 2;
        if (!wide && !tall) continue;
        const split = wide && (t.w >= t.h || !tall);
        const half = split ? Math.floor(t.w / 2) : Math.floor(t.h / 2);
        const kept: PlacedTile = split ? { ...t, w: t.w - half } : { ...t, h: t.h - half };
        const added: PlacedTile = split ? { ...t, id, x: right(kept), w: half } : { ...t, id, y: bottom(kept), h: half };
        return [...tiles.map((o) => (o === t ? kept : o)), added];
    }
    return [...tiles, { id, x: 0, y: Math.max(0, ...tiles.map(bottom)), w: COLS, h: 6 }];
}

function largestSpace(tiles: readonly PlacedTile[]): Rect | undefined {
    let best: Rect | undefined;
    for (let y = 0; y <= ROWS - MIN_H; y++) {
        for (let x = 0; x <= COLS - MIN_W; x++) {
            for (let w = MIN_W; w <= COLS - x; w++) {
                for (let h = MIN_H; h <= ROWS - y; h++) {
                    if (best && w * h <= best.w * best.h) continue;
                    const r = { x, y, w, h };
                    if (isFree(r, tiles)) best = r;
                }
            }
        }
    }
    return best;
}

/** Trade places and sizes. */
export function swapTiles(tiles: readonly PlacedTile[], a: BoardTile, b: BoardTile): PlacedTile[] {
    const ra = tiles.find((t) => t.id === a);
    const rb = tiles.find((t) => t.id === b);
    if (!ra || !rb) return [...tiles];
    return tiles.map((t) => (t.id === a ? place(t, rb) : t.id === b ? place(t, ra) : t));
}

/** Slide a tile to an open spot; no change when something is there. */
export function moveTile(tiles: readonly PlacedTile[], id: BoardTile, x: number, y: number): PlacedTile[] {
    const tile = tiles.find((t) => t.id === id);
    if (!tile) return [...tiles];
    const to = { x: clamp(x, 0, COLS - tile.w), y: clamp(y, 0, layoutRows(tiles) - tile.h), w: tile.w, h: tile.h };
    const others = tiles.filter((t) => t.id !== id);
    return isFree(to, others) ? tiles.map((t) => (t.id === id ? place(t, to) : t)) : [...tiles];
}

/** Move one step with the keyboard: into open space, else trade with the tile that way. */
export function stepTile(tiles: readonly PlacedTile[], id: BoardTile, dx: number, dy: number): PlacedTile[] {
    const tile = tiles.find((t) => t.id === id);
    if (!tile) return [...tiles];
    const next = { ...tile, x: tile.x + dx, y: tile.y + dy };
    if (next.x < 0 || right(next) > COLS || next.y < 0 || bottom(next) > layoutRows(tiles)) return [...tiles];
    const blocker = readingOrder(tiles).find((t) => t.id !== id && overlaps(t, next));
    return blocker ? swapTiles(tiles, id, blocker.id) : moveTile(tiles, id, next.x, next.y);
}

/**
 * Drag an edge ('n' 'e' 's' 'w') or corner ('se' …) by whole columns and rows.
 * Tiles that meet along that edge move it together, like panes of a window, so no
 * gaps open up. The edge stops where one of them would get too small.
 */
export function resizeTile(tiles: readonly PlacedTile[], id: BoardTile, dir: string, dCols: number, dRows: number): PlacedTile[] {
    let out = [...tiles];
    for (const edge of dir) out = moveEdge(out, id, edge, edge === 'e' || edge === 'w' ? dCols : dRows);
    return out;
}

function moveEdge(tiles: PlacedTile[], id: BoardTile, edge: string, by: number): PlacedTile[] {
    const tile = tiles.find((t) => t.id === id);
    if (!tile || !by) return tiles;
    const across = edge === 'e' || edge === 'w';
    const pos = across ? 'x' : 'y';
    const size = across ? 'w' : 'h';
    const min = across ? MIN_W : MIN_H;
    const limit = across ? COLS : layoutRows(tiles);
    const meets = across ? sharesRows : sharesCols;
    const line = edge === 'e' || edge === 's' ? tile[pos] + tile[size] : tile[pos];
    if (line === 0 && by < 0) return tiles;

    // Tiles ending at the line and tiles starting at it, joined through each other from this one.
    const ends = (t: PlacedTile) => t[pos] + t[size] === line;
    const starts = (t: PlacedTile) => t[pos] === line;
    const joined = new Set<PlacedTile>([tile]);
    for (const j of joined) {
        for (const t of tiles) {
            if (meets(t, j) && ((ends(j) && starts(t)) || (starts(j) && ends(t)))) joined.add(t);
        }
    }

    for (let step = Math.min(Math.abs(by), limit); step > 0; step--) {
        const to = line + step * Math.sign(by);
        if (to < 0 || to > limit) continue;
        const next = tiles.map((t) => {
            if (!joined.has(t)) return t;
            return ends(t) ? { ...t, [size]: to - t[pos] } : { ...t, [pos]: to, [size]: t[pos] + t[size] - to };
        });
        if (next.every((t, i) => t[size] >= min && isFree(t, next.slice(i + 1)))) return next;
    }
    return tiles;
}

/** Drop fully empty rows while the board is taller than the screen. */
export function closeRows(tiles: readonly PlacedTile[]): PlacedTile[] {
    let out = [...tiles];
    for (let y = 0; y < layoutRows(out) && layoutRows(out) > ROWS;) {
        if (out.some((t) => t.y <= y && y < bottom(t))) y++;
        else out = out.map((t) => (t.y > y ? { ...t, y: t.y - 1 } : t));
    }
    return out;
}
