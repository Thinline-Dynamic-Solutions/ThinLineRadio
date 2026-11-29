/*
 * *****************************************************************************
 * Copyright (C) 2026 Thinline Dynamic Solutions
 *
 * Licensed under the GNU GPL v3 (or later). See LICENSE.
 * ****************************************************************************
 */

import { ChangeDetectionStrategy, ChangeDetectorRef, Component, OnInit } from '@angular/core';
import { HttpClient } from '@angular/common/http';
import { MatSnackBar } from '@angular/material/snack-bar';
import { RdioScannerAdminService } from '../../admin.service';
import { serverErrorText } from '../../../bundle-picker/bundle-picker.component';

export interface SubscriptionBundle {
  id: string;
  name: string;
  description: string;
  monthlyPriceId: string;
  annualPriceId: string;
  memberGroupIds: number[];
  ceilingGroupId: number;
  maxMembers: number;
  taxMode: string;
  stripeTaxRateId: string;
  trialDays: number;
}

interface BundleMismatch {
  userId: number;
  email: string;
  issues: string[];
  detected: string;
}

interface GroupChoice {
  id: number;
  name: string;
}

@Component({
  selector: 'rdio-scanner-admin-subscription-bundles',
  templateUrl: './subscription-bundles.component.html',
  styleUrls: ['./subscription-bundles.component.scss'],
  changeDetection: ChangeDetectionStrategy.OnPush,
  standalone: false,
})
export class RdioScannerAdminSubscriptionBundlesComponent implements OnInit {
  bundles: SubscriptionBundle[] = [];
  groups: GroupChoice[] = [];
  warnings: string[] = [];
  mismatches: BundleMismatch[] = [];
  loading = false;
  saving = false;
  dirty = false;

  readonly trialChoices = [0, 1, 3, 7, 14, 21, 30];

  constructor(
    private http: HttpClient,
    private adminService: RdioScannerAdminService,
    private snackBar: MatSnackBar,
    private cdr: ChangeDetectorRef,
  ) {}

  ngOnInit(): void {
    this.load(false);
  }

  load(checkStripe: boolean): void {
    this.loading = true;
    const headers = this.adminService.getAuthHeaders();
    this.http.get<any>('/api/admin/groups', { headers }).subscribe({
      next: (res) => {
        this.groups = (res?.groups || [])
          .filter((g: any) => g.billingEnabled && (g.billingMode || 'all_users') === 'all_users')
          .map((g: any) => ({ id: g.id, name: g.name }))
          .sort((a: GroupChoice, b: GroupChoice) => a.name.localeCompare(b.name));
        this.cdr.markForCheck();
      },
    });
    const url = '/api/admin/subscription-bundles' + (checkStripe ? '?check=1' : '');
    this.http.get<any>(url, { headers }).subscribe({
      next: (res) => {
        this.bundles = (res?.bundles || []).map((b: SubscriptionBundle) => this.normalize(b));
        this.warnings = res?.warnings || [];
        this.mismatches = res?.mismatches || [];
        this.loading = false;
        this.dirty = false;
        if (checkStripe && !this.warnings.length) {
          this.snackBar.open('Stripe prices look good', 'Close', { duration: 3000 });
        }
        this.cdr.markForCheck();
      },
      error: (err) => {
        this.loading = false;
        this.snackBar.open(serverErrorText(err) || 'Failed to load bundles', 'Close', { duration: 5000 });
        this.cdr.markForCheck();
      },
    });
  }

  private normalize(b: Partial<SubscriptionBundle>): SubscriptionBundle {
    return {
      id: b.id || '',
      name: b.name || '',
      description: b.description || '',
      monthlyPriceId: b.monthlyPriceId || '',
      annualPriceId: b.annualPriceId || '',
      memberGroupIds: [...(b.memberGroupIds || [])],
      ceilingGroupId: b.ceilingGroupId || 0,
      maxMembers: b.maxMembers || 0,
      taxMode: b.taxMode || 'none',
      stripeTaxRateId: b.stripeTaxRateId || '',
      trialDays: b.trialDays || 0,
    };
  }

  addBundle(): void {
    this.bundles = [...this.bundles, this.normalize({})];
    this.markDirty();
  }

  removeBundle(index: number): void {
    const name = this.bundles[index]?.name || 'this bundle';
    if (!confirm(`Remove ${name}? Subscribers keep their current billing until they change plans.`)) {
      return;
    }
    this.bundles = this.bundles.filter((_, i) => i !== index);
    this.markDirty();
  }

  markDirty(): void {
    this.dirty = true;
    this.cdr.markForCheck();
  }

  /** Groups available as members: not already used by another bundle or as this bundle's ceiling. */
  memberChoices(bundle: SubscriptionBundle): GroupChoice[] {
    const taken = new Set<number>();
    for (const b of this.bundles) {
      if (b !== bundle) {
        b.memberGroupIds.forEach((id) => taken.add(id));
        if (b.ceilingGroupId) {
          taken.add(b.ceilingGroupId);
        }
      }
    }
    return this.groups.filter((g) => !taken.has(g.id) && g.id !== bundle.ceilingGroupId);
  }

  ceilingChoices(bundle: SubscriptionBundle): GroupChoice[] {
    const members = new Set(bundle.memberGroupIds);
    const otherMembers = new Set<number>();
    for (const b of this.bundles) {
      if (b !== bundle) {
        b.memberGroupIds.forEach((id) => otherMembers.add(id));
      }
    }
    return this.groups.filter((g) => !members.has(g.id) && !otherMembers.has(g.id));
  }

  groupName(id: number): string {
    return this.groups.find((g) => g.id === id)?.name || `Group ${id}`;
  }

  save(): void {
    this.saving = true;
    const headers = this.adminService.getAuthHeaders();
    const payload = this.bundles.map((b) => ({
      ...b,
      maxMembers: Math.max(0, Math.floor(Number(b.maxMembers) || 0)),
      trialDays: Number(b.trialDays) || 0,
    }));
    this.http.put<any>('/api/admin/subscription-bundles', { bundles: payload }, { headers }).subscribe({
      next: (res) => {
        this.saving = false;
        this.dirty = false;
        this.bundles = (res?.bundles || []).map((b: SubscriptionBundle) => this.normalize(b));
        this.warnings = res?.warnings || [];
        this.snackBar.open(
          this.warnings.length ? 'Bundles saved. Review the warnings below.' : 'Bundles saved',
          'Close',
          { duration: 4000 },
        );
        this.cdr.markForCheck();
      },
      error: (err) => {
        this.saving = false;
        this.snackBar.open(serverErrorText(err) || 'Failed to save bundles', 'Close', { duration: 6000 });
        this.cdr.markForCheck();
      },
    });
  }
}
