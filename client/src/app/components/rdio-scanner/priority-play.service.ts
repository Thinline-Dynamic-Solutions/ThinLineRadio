import { Injectable } from '@angular/core';
import { BehaviorSubject, Observable } from 'rxjs';

const STORAGE_KEY = 'tlr-priority-play-channels';

/** 0 = off, 1 = standard, 2 = P1, 3 = P2, 4 = P3 (#380). */
export type PriorityPlayLevel = 0 | 1 | 2 | 3 | 4;

/**
 * User-side priority queue ordering (#335, expanded #380 / #391).
 * Higher levels sort ahead of lower ones in the queue. P1+ also cuts a
 * lower-priority call that is already playing; the interrupted call resumes after.
 */
@Injectable({ providedIn: 'root' })
export class PriorityPlayService {
    private readonly levels = new Map<string, PriorityPlayLevel>();
    private readonly subject = new BehaviorSubject<Map<string, PriorityPlayLevel>>(new Map());

    constructor() {
        this.load();
    }

    private keyOf(systemId: number | string, talkgroupId: number | string): string {
        return `${systemId}:${talkgroupId}`;
    }

    private load(): void {
        try {
            const raw = window?.localStorage?.getItem(STORAGE_KEY);
            if (!raw) return;
            const parsed = JSON.parse(raw);
            if (Array.isArray(parsed)) {
                for (const item of parsed) {
                    if (typeof item === 'string' && item.includes(':')) {
                        this.levels.set(item, 1);
                    }
                }
            } else if (parsed && typeof parsed === 'object') {
                for (const [key, value] of Object.entries(parsed)) {
                    if (typeof key !== 'string' || !key.includes(':')) continue;
                    const level = this.normalizeLevel(value);
                    if (level > 0) {
                        this.levels.set(key, level);
                    }
                }
            }
            this.subject.next(new Map(this.levels));
        } catch {
            // Storage unavailable
        }
    }

    private normalizeLevel(value: unknown): PriorityPlayLevel {
        const n = typeof value === 'number' ? value : parseInt(String(value), 10);
        if (!Number.isFinite(n) || n <= 0) return 0;
        if (n >= 4) return 4;
        return n as PriorityPlayLevel;
    }

    private save(): void {
        try {
            const obj: Record<string, PriorityPlayLevel> = {};
            for (const [key, level] of this.levels.entries()) {
                if (level > 0) obj[key] = level;
            }
            window?.localStorage?.setItem(STORAGE_KEY, JSON.stringify(obj));
        } catch {
            // Storage unavailable
        }
        this.subject.next(new Map(this.levels));
    }

    changes(): Observable<Map<string, PriorityPlayLevel>> {
        return this.subject.asObservable();
    }

    getLevel(systemId: number | string | undefined, talkgroupId: number | string | undefined): PriorityPlayLevel {
        if (systemId == null || talkgroupId == null) return 0;
        return this.levels.get(this.keyOf(systemId, talkgroupId)) ?? 0;
    }

    isPriority(systemId: number | string | undefined, talkgroupId: number | string | undefined): boolean {
        return this.getLevel(systemId, talkgroupId) > 0;
    }

    /** Cycle 0 → 1 → 2 → 3 → 4 → 0. Returns the new level. */
    cycle(systemId: number | string, talkgroupId: number | string): PriorityPlayLevel {
        const k = this.keyOf(systemId, talkgroupId);
        const current = this.getLevel(systemId, talkgroupId);
        const next = (current >= 4 ? 0 : current + 1) as PriorityPlayLevel;
        if (next === 0) {
            this.levels.delete(k);
        } else {
            this.levels.set(k, next);
        }
        this.save();
        return next;
    }

    levelLabel(level: PriorityPlayLevel): string {
        switch (level) {
            case 1: return 'Std';
            case 2: return 'P1';
            case 3: return 'P2';
            case 4: return 'P3';
            default: return '';
        }
    }

    count(): number {
        return this.levels.size;
    }
}