/*
 * *****************************************************************************
 * Copyright (C) 2026 Thinline Dynamic Solutions
 *
 * Licensed under the GNU GPL v3 (or later). See LICENSE.
 * ****************************************************************************
 */

import { ChangeDetectionStrategy, ChangeDetectorRef, Component, EventEmitter, Input, OnChanges, Output, SimpleChanges } from '@angular/core';
import { HttpClient, HttpHeaders } from '@angular/common/http';
import { MatSnackBar } from '@angular/material/snack-bar';

export interface BundlePriceTier {
    upTo: number;
    unitAmount: number;
    flatAmount: number;
}

export interface BundlePrice {
    priceId: string;
    interval: string;
    intervalCount: number;
    currency: string;
    scheme: string;
    tiersMode: string;
    unitAmount: number;
    tiers: BundlePriceTier[];
}

export interface AccountBundle {
    id: string;
    name: string;
    description?: string;
    maxMembers: number;
    trialDays: number;
    prices: BundlePrice[];
    members: { groupId: number; name: string; description?: string }[];
    selectedGroupIds: number[];
    paidGroupIds: number[];
    hasCeiling: boolean;
    interval: string;
    ceiling?: {
        groupId: number;
        name: string;
        description?: string;
        pricingOptions: { priceId: string; label: string; amount: string }[];
        prices: BundlePrice[];
    };
}

export interface BundleCheckoutItem {
    groupId: number;
    priceId: string;
    name?: string;
    label?: string;
    amount?: string;
}

/** The server answers errors as plain text; older endpoints use {error}. */
export function serverErrorText(err: any): string {
    const body = err?.error;
    if (typeof body === 'string') {
        return body.trim();
    }
    return body?.error || '';
}

/** Cents Stripe charges per period for qty units of a price (matches the server). */
export function bundleTotalCents(price: BundlePrice | undefined, qty: number): number {
    if (!price || qty <= 0) {
        return 0;
    }
    if (price.scheme !== 'tiered' || !price.tiers?.length) {
        return (price.unitAmount || 0) * qty;
    }
    if (price.tiersMode === 'volume') {
        const tier = price.tiers.find((t) => !t.upTo || qty <= t.upTo);
        return tier ? (tier.flatAmount || 0) + (tier.unitAmount || 0) * qty : 0;
    }
    let total = 0;
    let prev = 0;
    for (const t of price.tiers) {
        const top = t.upTo && t.upTo < qty ? t.upTo : qty;
        if (top > prev) {
            total += (t.flatAmount || 0) + (t.unitAmount || 0) * (top - prev);
        }
        if (!t.upTo || t.upTo >= qty) {
            break;
        }
        prev = t.upTo;
    }
    return total;
}

@Component({
    selector: 'rdio-scanner-bundle-picker',
    templateUrl: './bundle-picker.component.html',
    styleUrls: ['./bundle-picker.component.scss'],
    changeDetection: ChangeDetectionStrategy.OnPush,
    standalone: false,
})
export class RdioScannerBundlePickerComponent implements OnChanges {
    @Input() bundle!: AccountBundle;
    @Input() pin = '';
    /** True when the listener has an active or trialing subscription to change in place. */
    @Input() subscribed = false;
    /** True when this bundle holds every paid tier the listener has. */
    @Input() lastPaid = false;
    /** planChanged is true when the change ended the subscription or switched All Access on or off. */
    @Output() changed = new EventEmitter<{ planChanged: boolean }>();
    /** Emitted instead of a plain confirm when emptying the bundle would cancel the subscription. */
    @Output() cancelAllRequested = new EventEmitter<() => void>();
    @Output() checkout = new EventEmitter<BundleCheckoutItem[]>();

    selected = new Set<number>();
    interval = 'month';
    saving = false;
    /** Listener holding All Access chose to go back to picking tiers. */
    choosingTiers = false;

    constructor(
        private http: HttpClient,
        private snackBar: MatSnackBar,
        private cdr: ChangeDetectorRef,
    ) {}

    ngOnChanges(changes: SimpleChanges): void {
        if (changes['bundle'] && this.bundle) {
            this.selected = new Set(this.bundle.selectedGroupIds || []);
            this.choosingTiers = false;
            if (this.bundle.interval) {
                this.interval = this.bundle.interval;
            } else if (!this.priceFor('month') && this.priceFor('year')) {
                this.interval = 'year';
            } else {
                this.interval = 'month';
            }
        }
    }

    get intervals(): string[] {
        return (this.bundle?.prices || []).map((p) => p.interval).filter((iv) => iv === 'month' || iv === 'year');
    }

    get canPickInterval(): boolean {
        return !this.subscribed && this.intervals.length > 1;
    }

    get showChecklist(): boolean {
        return !this.bundle.hasCeiling || this.choosingTiers;
    }

    priceFor(interval: string): BundlePrice | undefined {
        return (this.bundle?.prices || []).find((p) => p.interval === interval);
    }

    get currentPrice(): BundlePrice | undefined {
        return this.priceFor(this.interval);
    }

    get atCap(): boolean {
        return this.bundle.maxMembers > 0 && this.selected.size >= this.bundle.maxMembers;
    }

    isSelected(groupId: number): boolean {
        return this.selected.has(groupId);
    }

    toggle(groupId: number): void {
        if (this.selected.has(groupId)) {
            this.selected.delete(groupId);
        } else if (!this.atCap) {
            this.selected.add(groupId);
        }
        this.selected = new Set(this.selected);
        this.cdr.markForCheck();
    }

    get totalCents(): number {
        return bundleTotalCents(this.currentPrice, this.selected.size);
    }

    get paidTotalCents(): number {
        return bundleTotalCents(this.currentPrice, (this.bundle.paidGroupIds || []).length);
    }

    get ceilingPrice(): BundlePrice | undefined {
        return (this.bundle.ceiling?.prices || []).find((p) => p.interval === this.interval);
    }

    get ceilingAmountText(): string {
        const p = this.ceilingPrice;
        if (p) {
            return `${this.money(bundleTotalCents(p, 1), p.currency)}/${this.periodShort}`;
        }
        return this.bundle.ceiling?.pricingOptions?.[0]?.amount || '';
    }

    /** Suggest All Access once picking more would cost as much, or the cap is hit. */
    get recommendCeiling(): boolean {
        if (!this.bundle.ceiling || this.bundle.hasCeiling) {
            return false;
        }
        const p = this.ceilingPrice;
        return this.atCap || (!!p && this.selected.size > 0 && this.totalCents >= bundleTotalCents(p, 1));
    }

    get periodShort(): string {
        return this.interval === 'year' ? 'yr' : 'mo';
    }

    get dirty(): boolean {
        const original = new Set(this.bundle.selectedGroupIds || []);
        if (original.size !== this.selected.size) {
            return true;
        }
        for (const id of this.selected) {
            if (!original.has(id)) {
                return true;
            }
        }
        // Members that are not billed yet still need a checkout.
        const paid = new Set(this.bundle.paidGroupIds || []);
        return [...this.selected].some((id) => !paid.has(id));
    }

    get canSave(): boolean {
        if (this.saving || !this.dirty) {
            return false;
        }
        return this.subscribed || this.selected.size > 0;
    }

    get actionLabel(): string {
        if (!this.subscribed) {
            return 'Subscribe';
        }
        if (this.bundle.hasCeiling) {
            return `Switch to ${this.selected.size} selected`;
        }
        return this.selected.size === 0 ? 'Remove all' : 'Update plan';
    }

    money(cents: number, currency?: string): string {
        try {
            return new Intl.NumberFormat(undefined, {
                style: 'currency',
                currency: (currency || 'usd').toUpperCase(),
            }).format(cents / 100);
        } catch {
            return `$${(cents / 100).toFixed(2)}`;
        }
    }

    intervalLabel(iv: string): string {
        return iv === 'year' ? 'Annual' : 'Monthly';
    }

    startChoosingTiers(): void {
        this.choosingTiers = true;
        this.selected = new Set();
        this.cdr.markForCheck();
    }

    cancelChoosingTiers(): void {
        this.choosingTiers = false;
        this.selected = new Set(this.bundle.selectedGroupIds || []);
        this.cdr.markForCheck();
    }

    setInterval(iv: string): void {
        this.interval = iv;
        this.cdr.markForCheck();
    }

    save(): void {
        if (this.selected.size === 0 && this.subscribed && !this.bundle.hasCeiling) {
            if (this.lastPaid) {
                this.cancelAllRequested.emit(() => this.submit({ groupIds: [], ceiling: false }));
                return;
            }
            if (!confirm(`Remove every tier in ${this.bundle.name}? You will lose access to their channels.`)) {
                return;
            }
        }
        this.submit({ groupIds: [...this.selected], ceiling: false });
    }

    takeCeiling(): void {
        const name = this.bundle.ceiling?.name || 'All Access';
        if (this.subscribed && !confirm(`Switch to ${name}? Your individual selections will be replaced and the price difference prorated.`)) {
            return;
        }
        this.submit({ groupIds: [], ceiling: true });
    }

    private submit(change: { groupIds: number[]; ceiling: boolean }): void {
        if (!this.pin) {
            this.snackBar.open('Please log in to manage your subscription', 'Close', { duration: 3000 });
            return;
        }
        this.saving = true;
        this.cdr.markForCheck();
        const headers = new HttpHeaders().set('Authorization', `Bearer ${this.pin}`);
        this.http.post<any>('/api/subscription/bundle', {
            bundleId: this.bundle.id,
            groupIds: change.groupIds,
            ceiling: change.ceiling,
            interval: this.interval,
        }, { headers }).subscribe({
            next: (res) => {
                this.saving = false;
                if (res?.updated) {
                    this.snackBar.open(res.canceled ? 'Subscription canceled' : 'Plan updated', 'Close', { duration: 3000 });
                    this.changed.emit({ planChanged: !!res.canceled || change.ceiling !== this.bundle.hasCeiling });
                } else if (res?.needsCheckout && res.items?.length) {
                    this.checkout.emit(res.items);
                }
                this.cdr.markForCheck();
            },
            error: (err) => {
                this.saving = false;
                this.snackBar.open(serverErrorText(err) || 'Could not update your plan', 'Close', { duration: 6000 });
                this.cdr.markForCheck();
            },
        });
    }
}
