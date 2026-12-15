/*
 * *****************************************************************************
 * Copyright (C) 2025 Thinline Dynamic Solutions
 *
 * This program is free software: you can redistribute it and/or modify
 * it under the terms of the GNU General Public License as published by
 * the Free Software Foundation, either version 3 of the License, or
 * (at your option) any later version.
 * ****************************************************************************
 */

import { Component, EventEmitter, OnDestroy, OnInit, Output, ChangeDetectionStrategy } from '@angular/core';
import { HttpClient, HttpHeaders } from '@angular/common/http';
import { MatSnackBar } from '@angular/material/snack-bar';
import { DomSanitizer, SafeUrl } from '@angular/platform-browser';
import { Subscription } from 'rxjs';
import { RdioScannerConfig } from '../rdio-scanner';
import { RdioScannerService } from '../rdio-scanner.service';
import { listenLinkToken } from '../listen-link';
import { serverErrorText } from '../bundle-picker/bundle-picker.component';
import { PlanChangePreview, PlanChangeRow, ReplaceablePlan } from '../plan-review/plan-review.component';

@Component({
    selector: 'rdio-scanner-mobile-web-hub',
    templateUrl: './mobile-web-hub.component.html',
    styleUrls: ['./mobile-web-hub.component.scss'],
    changeDetection: ChangeDetectionStrategy.Eager,
    standalone: false
})
export class RdioScannerMobileWebHubComponent implements OnInit, OnDestroy {
    @Output() signOut = new EventEmitter<void>();
    @Output() requestLogin = new EventEmitter<void>();
    @Output() requestRegister = new EventEmitter<void>();

    branding = 'ThinLine Radio';
    userRegistrationEnabled = false;
    stripePaywallEnabled = false;

    config: RdioScannerConfig | null = null;
    accountInfo: any = null;
    loadingAccount = false;
    showCheckout = false;
    showChangeSubscription = false;
    userEmail = '';
    currentPriceId: string | null = null;
    checkoutItems: {
        groupId: number;
        priceId: string;
        name?: string;
        label?: string;
        amount?: string;
    }[] | null = null;
    addingTier = false;
    selectedTierPrice: { [groupId: number]: string } = {};
    selectedAvailableTierId: number | null = null;
    /** Price picks for unpaid memberships before Subscribe. */
    unpaidPriceSelection: { [groupId: number]: string } = {};

    isAndroid = false;
    isApple = false;
    /** Opens a share link (/l/{token}) in the app, which has the scanner. */
    appListenUrl: SafeUrl | null = null;

    private eventSub?: Subscription;

    constructor(
        private rdioScannerService: RdioScannerService,
        private http: HttpClient,
        private snackBar: MatSnackBar,
        private sanitizer: DomSanitizer,
    ) {}

    ngOnInit(): void {
        const initial = (window as any)?.initialConfig;
        if (initial?.branding) {
            this.branding = initial.branding;
        }
        this.userRegistrationEnabled = !!initial?.options?.userRegistrationEnabled;
        this.stripePaywallEnabled = !!initial?.options?.stripePaywallEnabled;

        const ua = navigator.userAgent || '';
        this.isAndroid = /Android/i.test(ua);
        const token = listenLinkToken();
        if (token) {
            const params = new URLSearchParams({ baseUrl: window.location.origin, link: token });
            // Custom scheme would be rewritten to unsafe: otherwise; the token is [A-Za-z0-9] only.
            this.appListenUrl = this.sanitizer.bypassSecurityTrustUrl(`thinlineradio://scanner-setup/listen?${params.toString()}`);
        }
        this.isApple = /iPhone|iPad|iPod/i.test(ua) || (navigator.platform === 'MacIntel' && (navigator as Navigator & { maxTouchPoints?: number }).maxTouchPoints! > 1);

        const existing = this.rdioScannerService.getConfig?.();
        if (existing) {
            this.config = existing;
        }
        this.eventSub = this.rdioScannerService.event.subscribe((event: any) => {
            if (event.config) {
                this.config = event.config;
            }
        });

        if (this.userRegistrationEnabled) {
            this.loadAccountInfo();
        }
    }

    ngOnDestroy(): void {
        this.eventSub?.unsubscribe();
    }

    onSignOutClick(): void {
        this.signOut.emit();
    }

    onLoginClick(): void {
        this.requestLogin.emit();
    }

    onRegisterClick(): void {
        this.requestRegister.emit();
    }

    private getPin(): string | undefined {
        const pin = window?.localStorage?.getItem('rdio-scanner-pin');
        return pin ? window.atob(pin) : undefined;
    }

    private getAuthHeaders(): HttpHeaders {
        const pin = this.getPin();
        const headers = new HttpHeaders();
        if (pin) {
            return headers.set('Authorization', `Bearer ${pin}`);
        }
        return headers;
    }

    /** Public tiers not sold through a bundle (bundle tiers have their own picker). */
    get plainAvailableTiers(): any[] {
        return (this.accountInfo?.availableTiers || []).filter((t: any) => !t.bundleId);
    }

    get accountPin(): string {
        return this.getPin() || '';
    }

    get isSubscribed(): boolean {
        const status = this.accountInfo?.subscriptionStatus;
        return !!this.accountInfo?.stripeSubscriptionId && (status === 'active' || status === 'trialing');
    }

    onBundleCheckout(items: { groupId: number; priceId: string; name?: string }[]): void {
        this.userEmail = this.accountInfo?.email || '';
        this.checkoutItems = items;
        this.showChangeSubscription = false;
        this.showCheckout = true;
    }

    loadAccountInfo(): void {
        this.loadingAccount = true;
        const pin = this.getPin();
        if (!pin) {
            this.loadingAccount = false;
            return;
        }
        const headers = this.getAuthHeaders();
        this.http
            .get<any>('/api/account', {
                headers,
                params: { pin: encodeURIComponent(pin) },
            })
            .subscribe({
                next: (account) => {
                    this.accountInfo = account;
                    this.userEmail = account.email || '';
                    this.currentPriceId = account.currentPriceId || null;
                    this.seedUnpaidPriceDefaults(account);
                    this.loadingAccount = false;
                },
                error: () => {
                    this.loadingAccount = false;
                },
            });
    }

    private seedUnpaidPriceDefaults(account: any): void {
        const unpaid = account?.unpaidCheckoutItems || [];
        for (const u of unpaid) {
            if (!this.unpaidPriceSelection[u.groupId] && u.pricingOptions?.length) {
                this.unpaidPriceSelection[u.groupId] = u.pricingOptions[0].priceId;
            }
        }
        const available = (account?.availableTiers || []).filter((t: any) => !t.bundleId);
        for (const t of available) {
            if (t.billingEnabled && t.pricingOptions?.length && !this.selectedTierPrice[t.groupId]) {
                this.selectedTierPrice[t.groupId] = t.pricingOptions[0].priceId;
            }
        }
        if (available.length && (this.selectedAvailableTierId == null
            || !available.some((t: any) => t.groupId === this.selectedAvailableTierId))) {
            this.selectedAvailableTierId = available[0].groupId;
        }
    }

    selectAvailableTier(groupId: number): void {
        this.selectedAvailableTierId = groupId;
        const t = (this.accountInfo?.availableTiers || []).find((x: any) => x.groupId === groupId);
        if (t?.billingEnabled && t.pricingOptions?.length && !this.selectedTierPrice[groupId]) {
            this.selectedTierPrice[groupId] = t.pricingOptions[0].priceId;
        }
    }

    setTierPrice(groupId: number, priceId: string): void {
        this.selectedAvailableTierId = groupId;
        this.selectedTierPrice[groupId] = priceId;
    }

    canAddSelectedTier(): boolean {
        if (this.addingTier || this.selectedAvailableTierId == null) {
            return false;
        }
        const t = (this.accountInfo?.availableTiers || []).find(
            (x: any) => x.groupId === this.selectedAvailableTierId
        );
        if (!t) {
            return false;
        }
        return !t.billingEnabled || !!this.selectedTierPrice[t.groupId];
    }

    addSelectedTier(): void {
        if (!this.canAddSelectedTier() || this.selectedAvailableTierId == null) {
            this.snackBar.open('Select one tier and a plan first', 'Close', { duration: 3000 });
            return;
        }
        this.addTier(this.selectedAvailableTierId, this.selectedTierPrice[this.selectedAvailableTierId]);
    }

    openBillingPortal(): void {
        const pin = this.getPin();
        if (!pin) {
            this.snackBar.open('Please log in to manage billing', 'Close', { duration: 3000 });
            return;
        }
        const headers = this.getAuthHeaders();
        const returnUrl = window.location.href;
        this.http
            .post<any>(
                '/api/billing/portal',
                { returnUrl },
                {
                    headers,
                    params: { pin: encodeURIComponent(pin) },
                },
            )
            .subscribe({
                next: (response) => {
                    if (response.url) {
                        window.location.href = response.url;
                    } else {
                        this.snackBar.open('Failed to open billing portal', 'Close', { duration: 3000 });
                    }
                },
                error: (error) => {
                    const message = error.error?.error || 'Failed to open billing portal';
                    this.snackBar.open(message, 'Close', { duration: 5000 });
                },
            });
    }

    openAdmin(): void {
        const pin = this.getPin();
        if (!pin) {
            window.location.href = '/admin';
            return;
        }
        this.http.post<{ token?: string }>('/api/admin/sso', { pin }).subscribe({
            next: (data) => {
                window.location.href = data?.token
                    ? `/admin?sso_token=${encodeURIComponent(data.token)}`
                    : '/admin';
            },
            error: () => {
                window.location.href = '/admin';
            },
        });
    }

    openCheckout(): void {
        if (!this.accountInfo?.email) {
            this.snackBar.open('Unable to get your email address', 'Close', { duration: 3000 });
            return;
        }
        this.userEmail = this.accountInfo.email;
        this.checkoutItems = this.buildUnpaidCheckoutItems();
        if (!this.checkoutItems?.length && !(this.accountInfo.pricingOptions?.length > 0)) {
            this.snackBar.open('No unpaid plans available to subscribe. Contact support if this persists.', 'Close', { duration: 5000 });
            return;
        }
        this.showCheckout = true;
        this.showChangeSubscription = false;
    }

    /**
     * The older "Change plan" flow replaces the subscription through a new
     * Checkout for one of the home tier's prices. It can't carry bundle items
     * or discounts, so it's only offered to listeners on a single regular
     * plan whose home tier still sells prices.
     */
    get canUseLegacyChangePlan(): boolean {
        const info = this.accountInfo;
        if (!info?.pricingOptions?.length) {
            return false;
        }
        return !(info.bundles || []).some((b: any) => (b.paidGroupIds || []).length || b.hasCeiling);
    }

    openChangeSubscription(): void {
        if (!this.accountInfo?.email) {
            this.snackBar.open('Unable to get your email address', 'Close', { duration: 3000 });
            return;
        }
        this.userEmail = this.accountInfo.email;
        this.checkoutItems = null;
        this.showChangeSubscription = true;
        this.showCheckout = true;
    }

    private buildUnpaidCheckoutItems(): {
        groupId: number;
        priceId: string;
        name?: string;
        label?: string;
        amount?: string;
    }[] | null {
        const unpaid = this.accountInfo?.unpaidCheckoutItems as any[] | undefined;
        const memberships = this.accountInfo?.memberships as any[] | undefined;
        const sources = (unpaid?.length ? unpaid : memberships?.filter((m: any) =>
            m.billingEnabled && m.selfBillable && !m.paid && m.pricingOptions?.length
        )) || [];
        if (!sources.length) {
            return null;
        }
        const items: {
            groupId: number;
            priceId: string;
            name?: string;
            label?: string;
            amount?: string;
        }[] = [];
        for (const src of sources) {
            const opts = src.pricingOptions || [];
            const selectedId = this.unpaidPriceSelection[src.groupId];
            const opt = opts.find((o: any) => o.priceId === selectedId) || opts[0];
            if (!opt?.priceId) {
                continue;
            }
            items.push({
                groupId: src.groupId,
                priceId: opt.priceId,
                name: src.name,
                label: opt.label,
                amount: opt.amount,
            });
        }
        return items.length ? items : null;
    }

    /** Regular paid plans the listener holds, which a bundle change can replace. */
    get replaceablePlans(): ReplaceablePlan[] {
        return (this.accountInfo?.memberships || [])
            .filter((m: any) => m.paid && !m.bundleId)
            .map((m: any) => ({ groupId: m.groupId, name: m.name }));
    }

    /** Adding a paid tier to a live subscription waits here for review. */
    tierReview: {
        groupId: number;
        priceId: string;
        rows: PlanChangeRow[];
        preview: PlanChangePreview | null;
        restartPreview: PlanChangePreview | null;
        restart: boolean;
        loading: boolean;
        error: string;
    } | null = null;

    /** A switch between monthly and annual billing waiting for review. */
    intervalReview: {
        to: string;
        rows: PlanChangeRow[];
        preview: PlanChangePreview | null;
        loading: boolean;
        error: string;
    } | null = null;
    switchingInterval = false;

    intervalLabel(interval: string): string {
        return interval === 'year' ? 'Annual' : interval === 'month' ? 'Monthly' : interval;
    }

    startIntervalSwitch(): void {
        const sw = this.accountInfo?.intervalSwitch;
        const pin = this.getPin();
        if (!sw?.available || !pin) {
            return;
        }
        const review = {
            to: sw.to,
            rows: [{ label: 'Billing', names: [`${this.intervalLabel(sw.current)} → ${this.intervalLabel(sw.to)}`] }],
            preview: null as PlanChangePreview | null,
            loading: true,
            error: '',
        };
        this.intervalReview = review;
        this.http.post<any>('/api/subscription/interval', { interval: sw.to, preview: true }, {
            headers: this.getAuthHeaders(),
            params: { pin: encodeURIComponent(pin) },
        }).subscribe({
            next: (res) => {
                if (this.intervalReview !== review) {
                    return;
                }
                review.loading = false;
                review.preview = res?.preview || null;
                if (!review.preview) {
                    review.error = 'Could not work out the price of this change.';
                }
            },
            error: (err) => {
                if (this.intervalReview !== review) {
                    return;
                }
                review.loading = false;
                review.error = serverErrorText(err) || 'Could not work out the price of this change.';
            },
        });
    }

    confirmIntervalSwitch(): void {
        const r = this.intervalReview;
        const pin = this.getPin();
        if (!r?.preview || !pin) {
            return;
        }
        this.switchingInterval = true;
        this.http.post<any>('/api/subscription/interval', { interval: r.to }, {
            headers: this.getAuthHeaders(),
            params: { pin: encodeURIComponent(pin) },
        }).subscribe({
            next: () => {
                this.switchingInterval = false;
                this.intervalReview = null;
                this.snackBar.open(`Switched to ${this.intervalLabel(r.to).toLowerCase()} billing`, 'Close', { duration: 3000 });
                this.loadAccountInfo();
                setTimeout(() => window.location.reload(), 1500);
            },
            error: (err) => {
                this.switchingInterval = false;
                if (this.intervalReview) {
                    this.intervalReview.error = serverErrorText(err) || 'Failed to change your billing period';
                }
            },
        });
    }

    dismissIntervalReview(): void {
        if (!this.switchingInterval) {
            this.intervalReview = null;
        }
    }

    addTier(groupId: number, priceId?: string): void {
        const pin = this.getPin();
        if (!pin) {
            this.snackBar.open('Please log in to manage your subscription', 'Close', { duration: 3000 });
            return;
        }
        if (!this.isSubscribed) {
            this.doAddTier(groupId, priceId);
            return;
        }
        const tier = (this.accountInfo?.availableTiers || []).find((t: any) => t.groupId === groupId);
        const review = {
            groupId,
            priceId: priceId || '',
            rows: [{ label: 'Adding', names: [tier?.name || 'this tier'] }],
            preview: null as PlanChangePreview | null,
            restartPreview: null as PlanChangePreview | null,
            restart: false,
            loading: true,
            error: '',
        };
        this.tierReview = review;
        this.http.post<any>('/api/subscription/groups/add', { groupId, priceId: priceId || '', preview: true }, {
            headers: this.getAuthHeaders(),
            params: { pin: encodeURIComponent(pin) },
        }).subscribe({
            next: (res) => {
                if (this.tierReview !== review) {
                    return;
                }
                if (res?.preview) {
                    review.loading = false;
                    review.preview = res.preview;
                    review.restartPreview = res.restartPreview || null;
                } else {
                    this.tierReview = null;
                    this.doAddTier(groupId, priceId);
                }
            },
            error: (err) => {
                if (this.tierReview !== review) {
                    return;
                }
                review.loading = false;
                review.error = serverErrorText(err) || 'Could not work out the price of this change.';
            },
        });
    }

    confirmTierReview(): void {
        const r = this.tierReview;
        if (!r?.preview) {
            return;
        }
        const restart = r.restart && !!r.restartPreview;
        this.doAddTier(r.groupId, r.priceId, restart ? 0 : r.preview.prorationDate, restart);
    }

    dismissTierReview(): void {
        if (!this.addingTier) {
            this.tierReview = null;
        }
    }

    private doAddTier(groupId: number, priceId?: string, prorationDate = 0, restartCycle = false): void {
        const pin = this.getPin();
        if (!pin) {
            return;
        }
        this.addingTier = true;
        const headers = this.getAuthHeaders();
        this.http.post<any>('/api/subscription/groups/add', { groupId, priceId: priceId || '', prorationDate, restartCycle }, {
            headers,
            params: { pin: encodeURIComponent(pin) },
        }).subscribe({
            next: (res) => {
                this.addingTier = false;
                this.tierReview = null;
                if (res.added) {
                    this.snackBar.open('Tier added to your subscription', 'Close', { duration: 3000 });
                    this.loadAccountInfo();
                    setTimeout(() => window.location.reload(), 1500);
                } else if (res.needsCheckout && priceId) {
                    if (!this.config) {
                        const existing = this.rdioScannerService.getConfig?.();
                        if (existing) {
                            this.config = existing;
                        }
                    }
                    if (!this.config?.options?.stripePublishableKey) {
                        this.snackBar.open(
                            'Billing is still loading. Wait a moment and try again.',
                            'Close',
                            { duration: 5000 }
                        );
                        return;
                    }
                    this.userEmail = this.accountInfo?.email || res.email || '';
                    const tier = (this.accountInfo?.availableTiers || []).find((t: any) => t.groupId === groupId);
                    const opt = (tier?.pricingOptions || []).find((o: any) => o.priceId === priceId);
                    this.checkoutItems = [{
                        groupId,
                        priceId,
                        name: tier?.name,
                        label: opt?.label,
                        amount: opt?.amount,
                    }];
                    this.showChangeSubscription = false;
                    this.showCheckout = true;
                }
            },
            error: (error) => {
                this.addingTier = false;
                if (this.tierReview) {
                    this.tierReview.error = serverErrorText(error) || 'Failed to add tier';
                    return;
                }
                this.snackBar.open(serverErrorText(error) || 'Failed to add tier', 'Close', { duration: 5000 });
            },
        });
    }

    /** Same rule as the desktop settings page: a paid sole tier can go when a fallback tier takes its place. */
    canRemoveMembership(m: any): boolean {
        if (!m?.selfBillable) {
            return false;
        }
        const onlyTier = m.isPrimary && (this.accountInfo?.memberships?.length || 0) <= 1;
        return !onlyTier || (m.billingEnabled && !!this.accountInfo?.fallbackTierName);
    }

    /** True when the tier is the only paid plan the listener holds. */
    private isLastPaidTier(groupId: number): boolean {
        const paid = (this.accountInfo?.memberships || []).filter((m: any) => m.paid);
        return paid.length > 0 && paid.every((m: any) => m.groupId === groupId);
    }

    /** Warning shown before removing the last paid plan, which cancels the subscription. */
    private lastPlanCancelText(): string {
        const parts = ['WARNING: Removing your last paid plan cancels your subscription.'];
        const end = Number(this.accountInfo?.subscriptionPeriodEnd) || 0;
        if (this.accountInfo?.subscriptionTrialing) {
            parts.push('Your free trial ends now and you won\'t be charged.');
        } else if (end > 0) {
            const date = new Date(end * 1000).toLocaleDateString(undefined, { dateStyle: 'long' });
            parts.push(`You keep access until ${date}, the end of the period you've paid for.`);
        }
        const fallback = this.accountInfo?.fallbackTierName || '';
        parts.push(fallback
            ? `After that, your account moves to ${fallback}.`
            : 'After that, you lose access to these systems.');
        return parts.join('\n\n');
    }

    removeTier(groupId: number): void {
        const endsSubscription = this.isSubscribed && this.isLastPaidTier(groupId);
        const question = endsSubscription
            ? this.lastPlanCancelText()
            : 'Remove this tier? You will lose access to its channels.';
        if (!confirm(question)) {
            return;
        }
        const pin = this.getPin();
        if (!pin) {
            return;
        }
        const headers = this.getAuthHeaders();
        const removed = (this.accountInfo?.memberships || []).find((m: any) => m.groupId === groupId);
        this.http.post<any>('/api/subscription/groups/remove', { groupId }, {
            headers,
            params: { pin: encodeURIComponent(pin) },
        }).subscribe({
            next: (res: any) => {
                this.snackBar.open(res?.canceled ? 'Subscription canceled' : 'Tier removed', 'Close', { duration: 3000 });
                this.loadAccountInfo();
                // Reload only when the plan itself changed, not for a bundle county edit.
                if (res?.canceled || !removed?.bundleId) {
                    setTimeout(() => window.location.reload(), 1500);
                }
            },
            error: (error) => {
                this.snackBar.open(serverErrorText(error) || 'Failed to remove tier', 'Close', { duration: 5000 });
            },
        });
    }

    onCheckoutSuccess(): void {
        this.showCheckout = false;
        this.showChangeSubscription = false;
        this.checkoutItems = null;
        window.location.reload();
    }

    onCheckoutCancel(): void {
        this.showCheckout = false;
        this.showChangeSubscription = false;
        this.checkoutItems = null;
    }

    isGroupAdminManaged(): boolean {
        if (!this.accountInfo) {
            return false;
        }
        const status = this.accountInfo.subscriptionStatusDisplay || this.accountInfo.subscriptionStatus;
        return (
            status === 'group_admin_managed' ||
            (this.accountInfo.billingRequired &&
                !this.accountInfo.isGroupAdmin &&
                this.accountInfo.subscriptionStatus === 'group_admin_managed')
        );
    }

    showBillingSection(): boolean {
        return this.userRegistrationEnabled && this.stripePaywallEnabled;
    }

    /**
     * The linked subscription still bills but its last payment failed
     * (past_due or unpaid). Plan changes and checkout are refused until the
     * invoice is paid, so the page offers the billing portal instead.
     */
    paymentProblem(): boolean {
        const s = this.accountInfo?.subscriptionStatus;
        return !!this.accountInfo?.stripeSubscriptionId && !!this.accountInfo?.stripeCustomerId
            && (s === 'past_due' || s === 'unpaid');
    }

    showSubscribeButton(): boolean {
        if (!this.accountInfo || this.isGroupAdminManaged() || this.paymentProblem()) {
            return false;
        }
        const active = this.accountInfo.subscriptionStatus === 'active'
            || this.accountInfo.subscriptionStatus === 'trialing';
        if (active && this.accountInfo.stripeSubscriptionId) {
            return false;
        }
        return !!(this.accountInfo.billingRequired
            || this.accountInfo.pinExpired
            || (this.accountInfo.unpaidCheckoutItems?.length > 0));
    }

    hasStoredPin(): boolean {
        return !!this.getPin();
    }

    unpaidSources(): any[] {
        return this.accountInfo?.unpaidCheckoutItems
            || (this.accountInfo?.memberships || []).filter((m: any) =>
                m.billingEnabled && m.selfBillable && !m.paid && m.pricingOptions?.length);
    }
}
