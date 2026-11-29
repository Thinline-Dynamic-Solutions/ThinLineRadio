/*
 * *****************************************************************************
 * Copyright (C) 2026 Thinline Dynamic Solutions
 *
 * Licensed under the GNU GPL v3 (or later). See LICENSE.
 * ****************************************************************************
 */

import { ChangeDetectionStrategy, Component, EventEmitter, Input, Output } from '@angular/core';

/** What the server's preview says a plan change will bill. Amounts in cents. */
export interface PlanChangePreview {
    dueNow: number;
    renewal: number;
    renewalDate: number;
    currency: string;
    trialing: boolean;
    prorationDate: number;
    /** Set on the "start my new plan today" preview. */
    restartsCycle?: boolean;
    lines?: { description: string; amount: number; now: boolean }[];
}

/** One row of the change summary, e.g. { label: 'Adding', names: ['KY - Boyd'] }. */
export interface PlanChangeRow {
    label: string;
    names: string[];
}

/** A regular paid plan the listener could drop as part of this change. */
export interface ReplaceablePlan {
    groupId: number;
    name: string;
}

/**
 * Review step shown before a change to a live subscription is applied: what
 * changes, what's charged now and at renewal, and optionally which existing
 * plans to replace. The parent fetches the preview and applies the change.
 */
@Component({
    selector: 'rdio-scanner-plan-review',
    templateUrl: './plan-review.component.html',
    styleUrls: ['./plan-review.component.scss'],
    changeDetection: ChangeDetectionStrategy.OnPush,
    standalone: false,
})
export class RdioScannerPlanReviewComponent {
    @Input() rows: PlanChangeRow[] = [];
    @Input() preview: PlanChangePreview | null = null;
    @Input() loading = false;
    @Input() busy = false;
    @Input() error = '';
    @Input() replaceable: ReplaceablePlan[] = [];
    @Input() replacing: number[] = [];
    @Output() replacingChange = new EventEmitter<number[]>();
    /** Preview for restarting the billing cycle today; offered as a second choice when present. */
    @Input() restartPreview: PlanChangePreview | null = null;
    @Input() restart = false;
    @Output() restartChange = new EventEmitter<boolean>();
    @Output() confirmed = new EventEmitter<void>();
    @Output() dismissed = new EventEmitter<void>();

    /** Stripe doesn't charge cards less than this (USD cents); smaller amounts roll onto the next invoice. */
    readonly minimumCharge = 50;

    /** The preview for the option the listener picked. */
    get active(): PlanChangePreview | null {
        return this.restart && this.restartPreview ? this.restartPreview : this.preview;
    }

    dateOf(p: PlanChangePreview | null): Date | null {
        return p?.renewalDate ? new Date(p.renewalDate * 1000) : null;
    }

    pick(restart: boolean): void {
        if (restart !== this.restart) {
            this.restartChange.emit(restart);
        }
    }

    isReplacing(groupId: number): boolean {
        return this.replacing.includes(groupId);
    }

    toggleReplace(groupId: number): void {
        const next = this.isReplacing(groupId)
            ? this.replacing.filter((id) => id !== groupId)
            : [...this.replacing, groupId];
        this.replacingChange.emit(next);
    }

    get keptPlans(): ReplaceablePlan[] {
        return this.replaceable.filter((p) => !this.isReplacing(p.groupId));
    }

    money(cents: number): string {
        const currency = (this.preview?.currency || 'usd').toUpperCase();
        try {
            return new Intl.NumberFormat(undefined, { style: 'currency', currency }).format(cents / 100);
        } catch {
            return `$${(cents / 100).toFixed(2)}`;
        }
    }

    abs(n: number): number {
        return Math.abs(n);
    }

    renewalDate(): Date | null {
        return this.dateOf(this.active);
    }
}
