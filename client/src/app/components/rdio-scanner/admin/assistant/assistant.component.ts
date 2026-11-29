/*
 * *****************************************************************************
 * Copyright (C) 2025 Thinline Dynamic Solutions
 *
 * This program is free software: you can redistribute it and/or modify
 * it under the terms of the GNU General Public License as published by
 * the Free Software Foundation, either version 3 of the License, or
 * (at your option) any later version.
 *
 * This program is distributed in the hope that it will be useful,
 * but WITHOUT ANY WARRANTY; without even the implied warranty of
 * MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
 * GNU General Public License for more details.
 *
 * You should have received a copy of the GNU General Public License
 * along with this program.  If not, see <http://www.gnu.org/licenses/>
 * ****************************************************************************
 */

import { Component, ElementRef, ViewChild, ChangeDetectionStrategy, ChangeDetectorRef, OnDestroy } from '@angular/core';
import { MatSnackBar } from '@angular/material/snack-bar';
import {
    CopilotMessage,
    CopilotPendingAction,
    CopilotStreamEvent,
    CopilotToolEvent,
    CopilotTranscriptMessage,
    CopilotTurnRequest,
    RdioScannerAdminService,
} from '../admin.service';

const CHAT_STORAGE_KEY = 'tlr-assistant-chat';
const AUTO_APPROVE_STORAGE_KEY = 'tlr-assistant-auto-approve';

@Component({
    selector: 'rdio-scanner-admin-assistant',
    styleUrls: ['./assistant.component.scss'],
    templateUrl: './assistant.component.html',
    changeDetection: ChangeDetectionStrategy.Eager,
    standalone: false
})
export class RdioScannerAdminAssistantComponent implements OnDestroy {
    messages: CopilotMessage[] = [];
    input = '';
    loading = false;
    error: string | null = null;
    statusText = '';
    activeTools: CopilotToolEvent[] = [];
    autoApprove = false;

    /** Pending changes currently unchecked by the admin (rejected on submit). */
    excluded = new Set<string>();

    readonly suggestions = [
        'What should I check first on this server?',
        'Are there any active system health alerts? Fix what you can.',
        'Find talkgroups with the wrong tag and correct them',
        'Which systems have had no calls in the last 24 hours?',
        'Show recent error logs and explain what is wrong',
    ];

    private transcript: CopilotTranscriptMessage[] = [];
    private abort?: AbortController;
    private softTimeoutId?: ReturnType<typeof setTimeout>;

    @ViewChild('thread') private threadEl?: ElementRef<HTMLDivElement>;
    @ViewChild('inputBox') private inputEl?: ElementRef<HTMLTextAreaElement>;

    constructor(
        private adminService: RdioScannerAdminService,
        private snackBar: MatSnackBar,
        private cdr: ChangeDetectorRef,
    ) {
        this.autoApprove = localStorage.getItem(AUTO_APPROVE_STORAGE_KEY) === '1';
        this.restore();
    }

    ngOnDestroy(): void {
        this.cancelInFlight();
    }

    /** The open approval request, if the latest assistant reply queued changes. */
    get openPending(): CopilotPendingAction[] {
        const last = this.messages[this.messages.length - 1];
        if (!last || last.role !== 'assistant' || last.decided || !last.pending?.length) {
            return [];
        }
        return last.pending;
    }

    get hasDangerousPending(): boolean {
        return this.openPending.some(p => p.dangerous && !this.excluded.has(p.id));
    }

    useSuggestion(text: string): void {
        this.input = text;
        this.inputEl?.nativeElement.focus();
    }

    setAutoApprove(on: boolean): void {
        this.autoApprove = on;
        localStorage.setItem(AUTO_APPROVE_STORAGE_KEY, on ? '1' : '0');
    }

    clearChat(): void {
        if (!this.messages.length) {
            return;
        }
        if (!confirm('Are you sure you want to clear the assistant chat?')) {
            return;
        }
        this.cancelInFlight();
        this.messages = [];
        this.transcript = [];
        this.excluded.clear();
        this.error = null;
        this.activeTools = [];
        this.statusText = '';
        this.persist();
    }

    cancel(): void {
        this.cancelInFlight();
        this.loading = false;
        this.statusText = '';
        this.activeTools = [];
        this.error = 'Cancelled';
        this.cdr.markForCheck();
    }

    togglePending(id: string, checked: boolean): void {
        if (checked) {
            this.excluded.delete(id);
        } else {
            this.excluded.add(id);
        }
    }

    approvePending(): void {
        const pending = this.openPending;
        if (!pending.length || this.loading) {
            return;
        }
        const approve = pending.filter(p => !this.excluded.has(p.id)).map(p => p.id);
        const reject = pending.filter(p => this.excluded.has(p.id)).map(p => p.id);
        if (approve.length && this.hasDangerousPending
            && !confirm('This includes changes that delete data or can\'t easily be undone. Apply them?')) {
            return;
        }
        this.decide(approve, reject);
    }

    rejectPending(): void {
        const pending = this.openPending;
        if (!pending.length || this.loading) {
            return;
        }
        this.decide([], pending.map(p => p.id));
    }

    async send(): Promise<void> {
        const text = this.input.trim();
        if (!text || this.loading) {
            return;
        }
        // A new message replaces any approval request still open.
        const stale = this.openPending.map(p => p.id);
        this.markDecided('rejected');
        this.input = '';
        this.messages = [...this.messages, { role: 'user', content: text }];
        await this.runTurn({ transcript: this.transcript, message: text, reject: stale.length ? stale : undefined });
    }

    onKeydown(event: KeyboardEvent): void {
        if (event.key === 'Enter' && !event.shiftKey) {
            event.preventDefault();
            void this.send();
        }
    }

    private decide(approve: string[], reject: string[]): void {
        this.markDecided(approve.length ? 'approved' : 'rejected');
        const label = approve.length
            ? `Approved ${approve.length} change${approve.length === 1 ? '' : 's'}${reject.length ? `, rejected ${reject.length}` : ''}`
            : `Rejected ${reject.length} change${reject.length === 1 ? '' : 's'}`;
        this.messages = [...this.messages, { role: 'user', content: label }];
        void this.runTurn({ transcript: this.transcript, approve, reject });
    }

    private markDecided(decision: 'approved' | 'rejected'): void {
        const last = this.messages[this.messages.length - 1];
        if (last?.role === 'assistant' && last.pending?.length && !last.decided) {
            this.messages = [...this.messages.slice(0, -1), { ...last, decided: decision }];
        }
        this.excluded.clear();
    }

    private async runTurn(request: Omit<CopilotTurnRequest, 'autoApprove'>): Promise<void> {
        this.error = null;
        this.loading = true;
        this.statusText = 'Starting…';
        this.activeTools = [];
        this.persist();
        this.scrollToBottom();

        this.abort = new AbortController();
        this.softTimeoutId = setTimeout(() => {
            if (this.loading) {
                this.snackBar.open('Still working — you can Cancel if this seems stuck.', 'OK', { duration: 5000 });
            }
        }, 300_000);

        const toolTranscript: CopilotToolEvent[] = [];
        try {
            const res = await this.adminService.copilotChatStream(
                { ...request, autoApprove: this.autoApprove },
                (ev: CopilotStreamEvent) => this.onStreamEvent(ev, toolTranscript),
                this.abort.signal,
            );
            if (res.transcript) {
                this.transcript = res.transcript;
            }
            this.messages = [
                ...this.messages,
                {
                    role: 'assistant',
                    content: res.message.content || (res.pending?.length ? 'These changes are ready for your approval.' : 'Done.'),
                    tools: toolTranscript.length ? [...toolTranscript] : undefined,
                    pending: res.pending?.length ? res.pending : undefined,
                },
            ];
        } catch (e: unknown) {
            const msg = e instanceof Error ? e.message : 'Assistant request failed';
            if (msg !== 'Cancelled') {
                this.error = msg;
                this.snackBar.open(msg, 'Dismiss', { duration: 6000 });
            }
        } finally {
            if (this.softTimeoutId) {
                clearTimeout(this.softTimeoutId);
                this.softTimeoutId = undefined;
            }
            this.abort = undefined;
            this.loading = false;
            this.statusText = '';
            this.activeTools = [];
            this.persist();
            this.scrollToBottom();
            this.cdr.markForCheck();
        }
    }

    private onStreamEvent(ev: CopilotStreamEvent, toolTranscript: CopilotToolEvent[]): void {
        switch (ev.type) {
            case 'status':
                this.statusText = ev.message || 'Working…';
                break;
            case 'tool_start': {
                const label = ev.message || ev.tool || 'tool';
                this.statusText = label;
                this.activeTools = [...this.activeTools, { name: label, status: 'running' }];
                toolTranscript.push({ name: label, status: 'running' });
                break;
            }
            case 'tool_end': {
                const label = ev.message || ev.tool || 'tool';
                const done: CopilotToolEvent = { name: label, status: 'done', summary: ev.summary };
                const idx = this.activeTools.findIndex(t => t.status === 'running' && t.name === label);
                this.activeTools = idx >= 0
                    ? this.activeTools.map((x, i) => i === idx ? done : x)
                    : [...this.activeTools, done];
                const tIdx = toolTranscript.findIndex(t => t.status === 'running' && t.name === label);
                if (tIdx >= 0) {
                    toolTranscript[tIdx] = done;
                } else {
                    toolTranscript.push(done);
                }
                break;
            }
            default:
                return;
        }
        this.scrollToBottom();
        this.cdr.markForCheck();
    }

    private persist(): void {
        try {
            sessionStorage.setItem(CHAT_STORAGE_KEY, JSON.stringify({ messages: this.messages, transcript: this.transcript }));
        } catch {
            // Storage full: keep the visible chat, drop the oldest tool history.
            this.transcript = this.transcript.slice(Math.floor(this.transcript.length / 2));
        }
    }

    private restore(): void {
        try {
            const raw = sessionStorage.getItem(CHAT_STORAGE_KEY);
            if (!raw) {
                return;
            }
            const saved = JSON.parse(raw) as { messages?: CopilotMessage[]; transcript?: CopilotTranscriptMessage[] };
            this.messages = Array.isArray(saved.messages) ? saved.messages : [];
            this.transcript = Array.isArray(saved.transcript) ? saved.transcript : [];
        } catch {
            sessionStorage.removeItem(CHAT_STORAGE_KEY);
        }
    }

    private cancelInFlight(): void {
        if (this.softTimeoutId) {
            clearTimeout(this.softTimeoutId);
            this.softTimeoutId = undefined;
        }
        this.abort?.abort();
        this.abort = undefined;
    }

    private scrollToBottom(): void {
        setTimeout(() => {
            const el = this.threadEl?.nativeElement;
            if (el) {
                el.scrollTop = el.scrollHeight;
            }
        }, 50);
    }
}
