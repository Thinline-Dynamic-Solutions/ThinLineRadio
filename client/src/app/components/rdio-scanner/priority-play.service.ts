import { Injectable } from '@angular/core';
import { BehaviorSubject, Observable } from 'rxjs';

const STORAGE_KEY = 'tlr-priority-play-channels';

/**
 * User-side Priority Play list (#335).
 * Empty by default (off). Channels in this list jump ahead of non-priority
 * calls in the live playback queue without interrupting the current call.
 */
@Injectable({ providedIn: 'root' })
export class PriorityPlayService {
    private readonly keys = new Set<string>();
    private readonly subject = new BehaviorSubject<Set<string>>(new Set());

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
                        this.keys.add(item);
                    }
                }
            }
            this.subject.next(new Set(this.keys));
        } catch {
            // Storage unavailable
        }
    }

    private save(): void {
        try {
            window?.localStorage?.setItem(STORAGE_KEY, JSON.stringify(Array.from(this.keys)));
        } catch {
            // Storage unavailable
        }
        this.subject.next(new Set(this.keys));
    }

    changes(): Observable<Set<string>> {
        return this.subject.asObservable();
    }

    isPriority(systemId: number | string | undefined, talkgroupId: number | string | undefined): boolean {
        if (systemId == null || talkgroupId == null) return false;
        return this.keys.has(this.keyOf(systemId, talkgroupId));
    }

    toggle(systemId: number | string, talkgroupId: number | string): boolean {
        const k = this.keyOf(systemId, talkgroupId);
        const nowPriority = !this.keys.has(k);
        if (nowPriority) {
            this.keys.add(k);
        } else {
            this.keys.delete(k);
        }
        this.save();
        return nowPriority;
    }

    count(): number {
        return this.keys.size;
    }
}
