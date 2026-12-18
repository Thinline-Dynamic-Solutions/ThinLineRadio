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

import { Component, Input, OnInit, OnDestroy, OnChanges, SimpleChanges, ChangeDetectorRef, ChangeDetectionStrategy } from '@angular/core';
import { MatSnackBar } from '@angular/material/snack-bar';
import { MatDialog } from '@angular/material/dialog';
import { AbstractControl, FormBuilder, FormGroup, FormArray, ValidationErrors, Validators } from '@angular/forms';
import { HttpClient } from '@angular/common/http';
import { PageEvent } from '@angular/material/paginator';
import { ListenerVisit, RdioScannerAdminService, System, Apikey } from '../../admin.service';
import { InviteUserDialogComponent, InvitationResultsDialogComponent, CreateUserDialogComponent, ResetPasswordDialogComponent } from './invite-user-dialog.component';
import { TransferUserDialogComponent } from './transfer-user-dialog.component';
import { DelayModerationDialogComponent, DelayModerationDialogData } from './delay-moderation-dialog.component';
import { AdminRoleDialogComponent, AdminRoleDialogData } from './admin-role-dialog.component';
import { RdioScannerAdminSystemsSelectComponent, SYSTEMS_SELECT_DIALOG_OPTIONS } from '../systems/select/select.component';
import { copyText } from '../../../clipboard.util';

export interface FCMToken {
    id: number;
    fcmToken: string;
    pushType: string;
    platform: string;
    sound: string;
    createdAt: string;
    lastUsed: string;
}

export interface User {
    id: number;
    email: string;
    verified: boolean;
    createdAt: string;
    lastLogin: string;
    /** Unix seconds; 0 = never logged in. Used for sorting. */
    lastLoginAt?: number;
    lastSeenIp?: string;
    lastSeenKind?: string;
    lastSeenHow?: string;
    lastSeenAuth?: string;
    lastSeenAt?: number;
    firstName: string;
    lastName: string;
    zipCode: string;
    systems: string;
    delay: number;
    systemDelays: string;
    talkgroupDelays: string;
    pin: string;
    pinExpiresAt: number;
    pinExpired?: boolean;
    connectionLimit: number;
    effectiveConnectionLimit?: number;
    userGroupId?: number;
    /** All groups this user belongs to (access is the union); always contains userGroupId. */
    userGroupIds?: number[];
    /** Primary group display name from GET /api/admin/users (avoids waiting on /groups). */
    userGroupName?: string;
    isGroupAdmin?: boolean;
    systemAdmin?: boolean;
    publicApiEnabled?: boolean;
    publicApiCapabilities?: {
        health?: boolean;
        transcripts?: boolean;
        alertWebhooks?: boolean;
        audio?: boolean;
    };
    pushSystemNoAudioAlerts?: boolean;
    pushApiKeyNoAudioAlerts?: boolean;
    muteSystemHealthAlerts?: boolean;
    systemNoAudioAlertSystems?: string;
    apiKeyNoAudioAlertApiKeys?: string;
    forcePasswordReset?: boolean;
    suspended?: boolean;
    stripeCustomerId: string;
    stripeSubscriptionId: string;
    subscriptionStatus: string;
    /** Unix timestamp; 0 / missing = no account expiration. */
    accountExpiresAt?: number;
    fcmTokens?: FCMToken[];
}

@Component({
    selector: 'rdio-scanner-admin-users',
    templateUrl: './users.component.html',
    styleUrls: ['./users.component.scss'],
    changeDetection: ChangeDetectionStrategy.Eager,
    standalone: false
})
export class RdioScannerAdminUsersComponent implements OnInit, OnDestroy, OnChanges {
    @Input() userRegistrationEnabled = false;
    /** When false, creating accounts does not lock open listening. */
    @Input() requireListenerSignIn = false;
    @Input() form?: FormArray;

    users: User[] = [];
    loading = false;
    error: string | null = null;

    // Table columns
    displayedColumns: string[] = ['select', 'avatar', 'user', 'group', 'status', 'lastLogin', 'actions'];

    // Expanded row for inline editing
    expandedUser: User | null = null;
    presenceVisits: ListenerVisit[] = [];
    presenceLoading = false;
    presenceForUserId = 0;

    // Multi-select for bulk actions
    selectedUserIds = new Set<number>();
    bulkDeleting = false;

    // Search, filters, sort, and pagination
    searchText = '';
    /** '' = all, 'none' = no group, otherwise group id as string. */
    groupFilter = '';
    /** '' = all; 'active' includes trialing; 'problem' = past_due/unpaid/incomplete. */
    subscriptionFilter = '';
    /** '' = all; pin_expired | account_expired | suspended | verified | unverified. */
    statusFilter = '';
    /** name | lastLoginDesc | lastLoginAsc */
    sortMode: 'name' | 'lastLoginDesc' | 'lastLoginAsc' = 'name';
    filteredUsers: User[] = [];
    paginatedUsers: User[] = [];
    pageSize = 25;
    pageIndex = 0;

    /** userId -> live device count from /api/admin/listeners */
    listeningDeviceCounts = new Map<number, number>();
    private listenersPollTimer: ReturnType<typeof setInterval> | null = null;
    
    // Editing functionality
    editingUser: User | null = null;
    editForm: FormGroup;
    saving = false;
    regeneratePinRequested = false;

    availableGroups: any[] = [];
    inviting = false;
    systems: System[] = [];
    defaultSystemDelay = 0;
    apikeys: Apikey[] = [];
    configGroups: any[] = [];
    configTags: any[] = [];
    systemDelayEntries: Array<{systemId: number, delay: number}> = [];
    talkgroupDelayEntries: Array<{systemId: number, talkgroupId: number, delay: number}> = [];
    publicApiKeysForEdit: Array<{
        id: number;
        name: string;
        keyPrefix: string;
        lastUsedAt: number;
        requestCount: number;
        disabled: boolean;
    }> = [];
    publicApiKeysLoading = false;
    private syncingGroupFields = false;

    /** Only validate ZIP format when the field has a value — blank is allowed. */
    private static optionalZipValidator(control: AbstractControl): ValidationErrors | null {
        const v = (control.value ?? '').toString().trim();
        if (!v) {
            return null;
        }
        return /^\d{5}(-\d{4})?$/.test(v) ? null : { pattern: true };
    }

    private static parseNoAudioAlertIds(raw?: string): number[] {
        const value = (raw ?? '').trim();
        if (!value || value === '[]') {
            return [];
        }
        try {
            const parsed = JSON.parse(value);
            if (!Array.isArray(parsed)) {
                return [];
            }
            return parsed.map((entry) => Number(entry)).filter((id) => Number.isFinite(id) && id > 0);
        } catch {
            return [];
        }
    }

    private static serializeNoAudioAlertIds(ids: number[] | null | undefined): string {
        const cleaned = (ids ?? []).map((id) => Number(id)).filter((id) => Number.isFinite(id) && id > 0);
        return JSON.stringify(cleaned);
    }

    /**
     * Normalizes a user's group memberships to unique positive ids and always
     * includes the primary group, matching the server-side invariant.
     */
    private static normalizeGroupIds(ids: number[] | null | undefined, primaryId?: number): number[] {
        const out: number[] = [];
        const seen = new Set<number>();
        const add = (raw: unknown) => {
            const id = Number(raw);
            if (Number.isFinite(id) && id > 0 && !seen.has(id)) {
                seen.add(id);
                out.push(id);
            }
        };
        add(primaryId);
        (ids ?? []).forEach(add);
        return out;
    }

    private static apiKeyOptionId(apikey: Apikey): number {
        return Number(apikey.id);
    }

    constructor(
        private adminService: RdioScannerAdminService,
        private matSnackBar: MatSnackBar,
        private matDialog: MatDialog,
        private cdr: ChangeDetectorRef,
        private fb: FormBuilder,
        private http: HttpClient
    ) {
        this.editForm = this.fb.group({
            email: ['', [Validators.required, Validators.email]],
            // firstName/lastName/zipCode are optional on the User model — many users
            // (SSO / invited) have them blank. Requiring them here left the form
            // permanently invalid and greyed out the Save button. Keep the ZIP format
            // check (it passes when empty) but don't force these fields.
            firstName: [''],
            lastName: [''],
            zipCode: ['', [RdioScannerAdminUsersComponent.optionalZipValidator]],
            verified: [false],
            systems: ['*'], // System and talkgroup access - '*' for all or JSON array
            delay: [0, [Validators.min(0)]],
            pin: [''],
            pinExpiresAt: [''], // datetime-local string format
            connectionLimit: [0, [Validators.min(0)]],
            systemDelays: [''],
            talkgroupDelays: [''],
            userGroupId: [0],
            userGroupIds: [[] as number[]],
            isGroupAdmin: [false],
            systemAdmin: [false],
            publicApiEnabled: [false],
            publicApiHealth: [false],
            publicApiTranscripts: [false],
            publicApiAlertWebhooks: [false],
            publicApiAudio: [false],
            systemNoAudioAlertSystemIds: [[] as number[]],
            apiKeyNoAudioAlertApiKeyIds: [[] as number[]],
            pushSystemNoAudioAlerts: [false],
            pushApiKeyNoAudioAlerts: [false],
            receiveSystemHealthAlerts: [true],
            forcePasswordReset: [false],
            suspended: [false],
            stripeCustomerId: [''],
            stripeSubscriptionId: [''],
            subscriptionStatus: ['']
        });

        // Keep primary and memberships in sync so the Users list label matches
        // what the admin just picked (issue #382).
        this.editForm.get('userGroupId')?.valueChanges.subscribe((primaryRaw) => {
            if (this.syncingGroupFields) return;
            const primary = Number(primaryRaw) || 0;
            const memberships = RdioScannerAdminUsersComponent.normalizeGroupIds(
                this.editForm.get('userGroupIds')?.value,
                primary,
            );
            this.syncingGroupFields = true;
            this.editForm.patchValue({ userGroupIds: memberships }, { emitEvent: false });
            this.syncingGroupFields = false;
        });
        this.editForm.get('userGroupIds')?.valueChanges.subscribe((idsRaw) => {
            if (this.syncingGroupFields) return;
            const memberships = RdioScannerAdminUsersComponent.normalizeGroupIds(idsRaw);
            const primary = Number(this.editForm.get('userGroupId')?.value) || 0;
            if (primary > 0 && memberships.includes(primary)) {
                return;
            }
            const nextPrimary = memberships[0] || 0;
            this.syncingGroupFields = true;
            this.editForm.patchValue(
                { userGroupId: nextPrimary, userGroupIds: memberships },
                { emitEvent: false },
            );
            this.syncingGroupFields = false;
        });
    }

    ngOnInit(): void {
        // Always load fresh from the API so dates and other server-side fields
        // are correct. The parent form is used for write-back only, not as the
        // source of truth for display data.
        this.loadUsers(true);
        this.loadGroups();
        this.loadSystems();
        this.loadApikeys();
        void this.refreshListeningCounts();
        this.listenersPollTimer = setInterval(() => {
            void this.refreshListeningCounts();
        }, 10000);
    }

    ngOnChanges(changes: SimpleChanges): void {
        if (changes['form'] && this.form) {
            // When form data is provided (e.g., from import for review), use it
            this.updateUsersFromForm();
        }
    }

    updateUsersFromForm(): void {
        if (this.form) {
            // Use getRawValue() so the disabled shadow array still reports values.
            this.users = this.form.getRawValue().map((user: any) => ({
                id: user.id || 0,
                email: user.email || '',
                firstName: user.firstName || '',
                lastName: user.lastName || '',
                zipCode: user.zipCode || '',
                verified: user.verified || false,
                createdAt: user.createdAt || '',
                lastLogin: user.lastLogin || '',
                lastLoginAt: Number(user.lastLoginAt) || 0,
                systems: user.systems || '',
                delay: user.delay || 0,
                systemDelays: user.systemDelays || '',
                talkgroupDelays: user.talkgroupDelays || '',
                settings: user.settings || '',
                pin: user.pin || '',
                pinExpiresAt: user.pinExpiresAt || 0,
                connectionLimit: user.connectionLimit || 0,
                userGroupId: user.userGroupId || 0,
                userGroupIds: RdioScannerAdminUsersComponent.normalizeGroupIds(user.userGroupIds, user.userGroupId),
                isGroupAdmin: user.isGroupAdmin || false,
                systemAdmin: user.systemAdmin || false,
                publicApiEnabled: user.publicApiEnabled || false,
                publicApiCapabilities: user.publicApiCapabilities || {},
                systemNoAudioAlertSystemIds: RdioScannerAdminUsersComponent.parseNoAudioAlertIds(user.systemNoAudioAlertSystems),
                apiKeyNoAudioAlertApiKeyIds: RdioScannerAdminUsersComponent.parseNoAudioAlertIds(user.apiKeyNoAudioAlertApiKeys),
                pushSystemNoAudioAlerts: user.pushSystemNoAudioAlerts || false,
                pushApiKeyNoAudioAlerts: user.pushApiKeyNoAudioAlerts || false,
                receiveSystemHealthAlerts: !user.muteSystemHealthAlerts,
                forcePasswordReset: user.forcePasswordReset || false,
                suspended: user.suspended || false,
                stripeCustomerId: user.stripeCustomerId || '',
                stripeSubscriptionId: user.stripeSubscriptionId || '',
                subscriptionStatus: user.subscriptionStatus || '',
                accountExpiresAt: user.accountExpiresAt || 0,
                pinExpired: !!user.pinExpired,
            })).map((user: User) => ({
                ...user,
                pinExpired: this.isPinExpired(user),
            }));
            this.sortUsers();
            this.applyFilter();
            this.cdr.detectChanges();
        }
    }

    /** Sort key for A–Z list order: last/first name when present, otherwise email. */
    private getUserSortKey(user: User): string {
        const name = `${user.lastName || ''} ${user.firstName || ''}`.trim();
        return (name || user.email || '').toLowerCase();
    }

    private sortUsers(): void {
        this.users.sort((a, b) => {
            if (this.sortMode === 'lastLoginDesc' || this.sortMode === 'lastLoginAsc') {
                const aAt = Number(a.lastLoginAt) || 0;
                const bAt = Number(b.lastLoginAt) || 0;
                // Never-logged (0): last for newest-first, first for oldest-first.
                if (aAt === 0 && bAt === 0) {
                    return this.getUserSortKey(a).localeCompare(this.getUserSortKey(b), undefined, { sensitivity: 'base' });
                }
                if (aAt === 0) {
                    return this.sortMode === 'lastLoginDesc' ? 1 : -1;
                }
                if (bAt === 0) {
                    return this.sortMode === 'lastLoginDesc' ? -1 : 1;
                }
                const cmp = aAt - bAt;
                if (cmp !== 0) {
                    return this.sortMode === 'lastLoginDesc' ? -cmp : cmp;
                }
            }
            return this.getUserSortKey(a).localeCompare(this.getUserSortKey(b), undefined, { sensitivity: 'base' });
        });
    }

    onSortModeChange(): void {
        this.pageIndex = 0;
        this.sortUsers();
        this.applyFilter();
    }

    async loadSystems(): Promise<void> {
        const config = await this.adminService.getConfig();
        this.systems = config.systems || [];
        this.defaultSystemDelay = config.options?.defaultSystemDelay || 0;
        
        // Also store groups and tags for the system selection dialog
        this.configGroups = config.groups || [];
        this.configTags = config.tags || [];
    }

    async loadApikeys(): Promise<void> {
        try {
            this.apikeys = await this.adminService.getApikeys();
        } catch {
            this.apikeys = [];
        }
    }

    apiKeyOptionId(apikey: Apikey): number {
        return RdioScannerAdminUsersComponent.apiKeyOptionId(apikey);
    }

    getTalkgroupsForSystem(systemId: number): any[] {
        const system = this.systems.find(s => s.id === systemId);
        return system?.talkgroups || [];
    }

    addSystemDelay(): void {
        this.systemDelayEntries.push({ systemId: 0, delay: 0 });
    }

    removeSystemDelay(index: number): void {
        this.systemDelayEntries.splice(index, 1);
    }

    addTalkgroupDelay(): void {
        this.talkgroupDelayEntries.push({ systemId: 0, talkgroupId: 0, delay: 0 });
    }

    removeTalkgroupDelay(index: number): void {
        this.talkgroupDelayEntries.splice(index, 1);
    }

    loadGroups(): void {
        this.http.get('/api/admin/groups', { headers: this.adminService.getAuthHeaders() }).subscribe({
            next: (response: any) => {
                this.availableGroups = response.groups || [];
            },
            error: (error) => {
                console.error('Failed to load groups', error);
            }
        });
    }

    openInviteDialog(): void {
        const dialogRef = this.matDialog.open(InviteUserDialogComponent, {
            width: '600px',
            data: { groups: this.availableGroups }
        });

        dialogRef.afterClosed().subscribe(result => {
            if (result && result.emails && result.emails.length > 0) {
                this.inviteUsers(result.emails, result.groupId);
            }
        });
    }

    inviteUsers(emails: string[], groupId: number): void {
        if (emails.length === 0) {
            return;
        }

        this.inviting = true;
        const results: Array<{ email: string; success: boolean; message: string }> = [];
        let completed = 0;

        // Send invitations sequentially to avoid overwhelming the server
        const sendNext = (index: number) => {
            if (index >= emails.length) {
                this.inviting = false;
                this.showInvitationResults(results);
                return;
            }

            const email = emails[index];
            this.http.post('/api/admin/invitations', { email, groupId }, { headers: this.adminService.getAuthHeaders() }).subscribe({
                next: () => {
                    results.push({ email, success: true, message: 'Invitation sent successfully' });
                    completed++;
                    sendNext(index + 1);
                },
                error: (error) => {
                    const message = error.error?.message || error.error?.error || 'Failed to send invitation';
                    results.push({ email, success: false, message });
                    completed++;
                    sendNext(index + 1);
                }
            });
        };

        sendNext(0);
    }

    showInvitationResults(results: Array<{ email: string; success: boolean; message: string }>): void {
        const successCount = results.filter(r => r.success).length;
        const failureCount = results.filter(r => !r.success).length;

        if (failureCount === 0) {
            // All successful
            this.matSnackBar.open(
                `Successfully sent ${successCount} invitation${successCount !== 1 ? 's' : ''}`,
                'Close',
                { duration: 5000, panelClass: ['success-snackbar'] }
            );
        } else if (successCount === 0) {
            // All failed
            this.matSnackBar.open(
                `Failed to send all ${failureCount} invitation${failureCount !== 1 ? 's' : ''}`,
                'Close',
                { duration: 5000, panelClass: ['error-snackbar'] }
            );
        } else {
            // Mixed results - show detailed dialog
            const dialogRef = this.matDialog.open(InvitationResultsDialogComponent, {
                width: '600px',
                data: { results, successCount, failureCount }
            });
        }
    }

    inviteUser(email: string, groupId: number): void {
        this.inviting = true;
        this.http.post('/api/admin/invitations', { email, groupId }, { headers: this.adminService.getAuthHeaders() }).subscribe({
            next: () => {
                this.inviting = false;
                this.matSnackBar.open(`Invitation sent to ${email}`, 'Close', {
                    duration: 3000,
                    panelClass: ['success-snackbar']
                });
            },
            error: (error) => {
                this.inviting = false;
                this.matSnackBar.open(error.error?.message || 'Failed to send invitation', 'Close', {
                    duration: 3000,
                    panelClass: ['error-snackbar']
                });
            }
        });
    }

    openCreateUserDialog(): void {
        if (!this.requireListenerSignIn && this.users.length === 0) {
            const proceed = confirm(
                'Listeners can still connect without signing in after you create this account.\n\n' +
                'Sign-in is controlled by Options → Require listener sign-in — creating users no longer locks the scanner by itself.\n\n' +
                'Continue creating the user?',
            );
            if (!proceed) {
                return;
            }
        }

        const dialogRef = this.matDialog.open(CreateUserDialogComponent, {
            width: '500px',
            data: { groups: this.availableGroups }
        });

        dialogRef.afterClosed().subscribe(result => {
            if (result) {
                this.createUser(result);
            }
        });
    }

    createUser(userData: any): void {
        this.saving = true;
        this.http.post('/api/admin/users/create', userData, { headers: this.adminService.getAuthHeaders() }).subscribe({
            next: (response: any) => {
                this.saving = false;
                this.matSnackBar.open(`User created successfully. PIN: ${response.pin}`, 'Close', {
                    duration: 10000,
                    panelClass: ['success-snackbar']
                });
                this.refreshUsers();
            },
            error: (error) => {
                this.saving = false;
                const message = error.error?.error || error.error?.message || 'Failed to create user';
                this.matSnackBar.open(message, 'Close', {
                    duration: 5000,
                    panelClass: ['error-snackbar']
                });
            }
        });
    }

    openResetPasswordDialog(user: User): void {
        const dialogRef = this.matDialog.open(ResetPasswordDialogComponent, {
            width: '450px',
            data: { userId: user.id, userEmail: user.email }
        });

        dialogRef.afterClosed().subscribe(result => {
            if (result) {
                this.resetUserPassword(user.id, result.newPassword);
            }
        });
    }

    resetUserPassword(userId: number, newPassword: string): void {
        this.saving = true;
        this.http.post(`/api/admin/users/${userId}/reset-password`, { newPassword }, { headers: this.adminService.getAuthHeaders() }).subscribe({
            next: () => {
                this.saving = false;
                this.matSnackBar.open('Password reset successfully', 'Close', {
                    duration: 3000,
                    panelClass: ['success-snackbar']
                });
            },
            error: (error) => {
                this.saving = false;
                const message = error.error?.error || error.error?.message || 'Failed to reset password';
                this.matSnackBar.open(message, 'Close', {
                    duration: 5000,
                    panelClass: ['error-snackbar']
                });
            }
        });
    }

    selectUserSystems(): void {
        if (!this.editingUser) {
            return;
        }

        try {
            const groupsArray = this.fb.array(
                this.configGroups.map((group: any) => this.adminService.newGroupForm(group))
            );
            const tagsArray = this.fb.array(
                this.configTags.map((tag: any) => this.adminService.newTagForm(tag))
            );
            const systemsArray = this.fb.array(
                this.systems.map((system: any) => this.adminService.newSystemForm(system, true, true))
            );

            const currentAccess = this.parseSystemsAccess(this.editForm.get('systems')?.value);
            const rootForm = this.fb.group({
                groups: groupsArray,
                tags: tagsArray,
                systems: systemsArray,
                access: this.fb.group({
                    systems: [currentAccess],
                }),
            });
            const accessForm = rootForm.get('access') as FormGroup;

            const matDialogRef = this.matDialog.open(RdioScannerAdminSystemsSelectComponent, {
                ...SYSTEMS_SELECT_DIALOG_OPTIONS,
                data: { access: accessForm, rawSystems: this.systems },
            });

            matDialogRef.afterClosed().subscribe((data) => {
                if (data !== null && data !== undefined) {
                    this.editForm.get('systems')?.setValue(data);
                    this.editForm.markAsDirty();
                    this.cdr.markForCheck();
                }
            });
        } catch (error) {
            console.error('Error in selectUserSystems:', error);
            this.matSnackBar.open('Error opening system selection: ' + error, 'Close', {
                duration: 5000,
                panelClass: ['error-snackbar']
            });
        }
    }

    /** Normalize stored systems access (JSON string, array, or '*') for the picker. */
    private parseSystemsAccess(value: any): '*' | Array<{ id: number; talkgroups: number[] | '*' }> {
        if (value === '*' || value === '' || value == null) {
            return '*';
        }
        let parsed = value;
        if (typeof value === 'string') {
            const trimmed = value.trim();
            if (!trimmed || trimmed === '*') {
                return '*';
            }
            try {
                parsed = JSON.parse(trimmed);
            } catch {
                return '*';
            }
        }
        if (!Array.isArray(parsed)) {
            return '*';
        }
        if (typeof parsed[0] === 'number') {
            return parsed.map((id: number) => ({ id, talkgroups: '*' as const }));
        }
        return parsed;
    }

    get userSystemsAccessIsAll(): boolean {
        return this.parseSystemsAccess(this.editForm.get('systems')?.value) === '*';
    }

    get userSystemsAccessSummary(): string {
        const access = this.parseSystemsAccess(this.editForm.get('systems')?.value);
        if (access === '*') {
            return 'All systems';
        }
        const n = access.length;
        if (n === 0) {
            return 'No systems';
        }
        return n === 1 ? '1 system (custom)' : `${n} systems (custom)`;
    }

    ngOnDestroy(): void {
        if (this.listenersPollTimer) {
            clearInterval(this.listenersPollTimer);
            this.listenersPollTimer = null;
        }
    }

    private async refreshListeningCounts(): Promise<void> {
        try {
            const snapshot = await this.adminService.getListeners();
            const next = new Map<number, number>();
            for (const listener of snapshot?.listeners || []) {
                if (listener.anonymous || !listener.userId) {
                    continue;
                }
                next.set(listener.userId, listener.deviceCount || listener.devices?.length || 0);
            }
            this.listeningDeviceCounts = next;
            this.cdr.detectChanges();
        } catch {
            // Non-fatal: Users table still works without live listening chips.
        }
    }

    listeningDeviceCount(user: User): number {
        if (!user?.id) {
            return 0;
        }
        return this.listeningDeviceCounts.get(user.id) || 0;
    }

    async loadUsers(forceReload: boolean = false): Promise<void> {
        // If form data is provided and not forcing reload, use it instead of loading from backend
        if (this.form && !forceReload) {
            this.updateUsersFromForm();
            return;
        }

        this.loading = true;
        this.error = null;

        try {
            const users = await this.adminService.getAllUsers();
            this.users = users.map((user: User) => ({
                ...user,
                pinExpired: this.isPinExpired(user),
            }));
            this.sortUsers();

            // Also update the parent form if it exists
            if (this.form) {
                this.form.clear();
                users.forEach((user: any) => {
                    this.form!.push(this.adminService.newUserForm(user));
                });
            }
            
            this.applyFilter(); // Apply filter and pagination
            this.loading = false;
            this.cdr.detectChanges(); // Trigger change detection
        } catch (error) {
            console.error('Failed to load users:', error);
            this.error = 'Failed to load users';
            this.loading = false;
            this.cdr.detectChanges(); // Trigger change detection
            this.matSnackBar.open('Failed to load users', 'Close', {
                duration: 3000,
                panelClass: ['error-snackbar']
            });
        }
    }

    async refreshUsers(): Promise<void> {
        await this.loadUsers(true);
    }

    async deleteUser(user: User): Promise<void> {
        if (!confirm(`Are you sure you want to delete user ${user.email}?`)) {
            return;
        }

        try {
            await this.adminService.deleteUser(user.id);
            this.selectedUserIds.delete(user.id);
            this.matSnackBar.open(`User ${user.email} deleted successfully`, 'Close', {
                duration: 3000,
                panelClass: ['success-snackbar']
            });
            // Force reload from backend to remove deleted user and update parent form
            await this.loadUsers(true);
            // Mark parent form as dirty
            if (this.form && this.form.parent) {
                this.form.parent.markAsDirty();
            }
        } catch (error: any) {
            console.error('Failed to delete user:', error);
            const msg = error?.error?.error || error?.message || 'Failed to delete user';
            this.matSnackBar.open(msg, 'Close', {
                duration: 4000,
                panelClass: ['error-snackbar']
            });
        }
    }

    async setUserSuspended(user: User, suspended: boolean): Promise<void> {
        const action = suspended ? 'suspend' : 'unsuspend';
        const confirmMsg = suspended
            ? `Suspend ${user.email}? They will be unable to log in or connect until unsuspended.`
            : `Unsuspend ${user.email}? They will regain normal access.`;
        if (!confirm(confirmMsg)) {
            return;
        }

        try {
            await this.adminService.setUserSuspended(user.id, suspended);
            this.matSnackBar.open(
                suspended ? `Suspended ${user.email}` : `Unsuspended ${user.email}`,
                'Close',
                { duration: 3000, panelClass: ['success-snackbar'] },
            );
            await this.loadUsers(true);
            if (this.form && this.form.parent) {
                this.form.parent.markAsDirty();
            }
        } catch (error: any) {
            console.error(`Failed to ${action} user:`, error);
            const msg = error?.error?.error || error?.message || `Failed to ${action} user`;
            this.matSnackBar.open(msg, 'Close', {
                duration: 4000,
                panelClass: ['error-snackbar']
            });
        }
    }

    get selectedCount(): number {
        return this.selectedUserIds.size;
    }

    get allFilteredSelected(): boolean {
        return this.filteredUsers.length > 0
            && this.filteredUsers.every(u => this.selectedUserIds.has(u.id));
    }

    isUserSelected(user: User): boolean {
        return this.selectedUserIds.has(user.id);
    }

    toggleUserSelection(user: User, checked: boolean): void {
        if (checked) {
            this.selectedUserIds.add(user.id);
        } else {
            this.selectedUserIds.delete(user.id);
        }
    }

    toggleSelectAllFiltered(checked: boolean): void {
        if (checked) {
            this.filteredUsers.forEach(u => this.selectedUserIds.add(u.id));
        } else {
            this.filteredUsers.forEach(u => this.selectedUserIds.delete(u.id));
        }
    }

    clearSelection(): void {
        this.selectedUserIds.clear();
    }

    async bulkDeleteSelected(): Promise<void> {
        const ids = Array.from(this.selectedUserIds);
        if (ids.length === 0 || this.bulkDeleting) {
            return;
        }
        if (!confirm(`Delete ${ids.length} selected user${ids.length === 1 ? '' : 's'}? This cannot be undone.`)) {
            return;
        }

        this.bulkDeleting = true;
        try {
            const result = await this.adminService.bulkDeleteUsers(ids);
            const deleted = result.deleted?.length || 0;
            const failed = result.failed?.length || 0;
            this.selectedUserIds.clear();
            if (failed === 0) {
                this.matSnackBar.open(`Deleted ${deleted} user${deleted === 1 ? '' : 's'}.`, 'Close', {
                    duration: 4000,
                    panelClass: ['success-snackbar']
                });
            } else {
                const firstErr = result.failed[0]?.error || 'unknown error';
                this.matSnackBar.open(
                    `Deleted ${deleted}, failed ${failed}. ${firstErr}`,
                    'Close',
                    { duration: 7000, panelClass: ['error-snackbar'] }
                );
            }
            await this.loadUsers(true);
            if (this.form && this.form.parent) {
                this.form.parent.markAsDirty();
            }
        } catch (error: any) {
            console.error('Bulk delete failed:', error);
            const msg = error?.error?.error || error?.message || 'Bulk delete failed';
            this.matSnackBar.open(msg, 'Close', {
                duration: 5000,
                panelClass: ['error-snackbar']
            });
        } finally {
            this.bulkDeleting = false;
            this.cdr.detectChanges();
        }
    }

    resendVerificationEmail(user: User): void {
        // Use fetch for this public API since it doesn't need admin authentication
        fetch('/api/user/resend-verification', {
            method: 'POST',
            headers: {
                'Content-Type': 'application/json'
            },
            body: JSON.stringify({ email: user.email })
        }).then(response => {
            if (response.ok) {
                this.matSnackBar.open(`Verification email sent to ${user.email}`, 'Close', {
                    duration: 3000,
                    panelClass: ['success-snackbar']
                });
            } else {
                throw new Error('Failed to resend verification email');
            }
        }).catch(error => {
            console.error('Failed to resend verification email:', error);
            this.matSnackBar.open('Failed to resend verification email', 'Close', {
                duration: 3000,
                panelClass: ['error-snackbar']
            });
        });
    }

    // Table / row helpers
    getUserInitials(user: User): string {
        const first = (user.firstName || '').trim();
        const last = (user.lastName || '').trim();
        if (first && last) {
            return (first[0] + last[0]).toUpperCase();
        }
        if (first) {
            return first.slice(0, 2).toUpperCase();
        }
        return (user.email || '?').slice(0, 2).toUpperCase();
    }

    toggleEditRow(user: User): void {
        if (this.expandedUser?.id === user.id) {
            this.cancelEdit();
        } else {
            this.startEdit(user);
        }
    }

    // Editing methods
    startEdit(user: User): void {
        this.expandedUser = user;
        this.editingUser = user;
        this.regeneratePinRequested = false;
        void this.loadPresence(user);
        
        // Convert epoch seconds to datetime-local format (YYYY-MM-DDTHH:mm)
        let pinExpiresAtValue = '';
        if (user.pinExpiresAt && user.pinExpiresAt > 0) {
            const date = new Date(user.pinExpiresAt * 1000);
            // Format as YYYY-MM-DDTHH:mm for datetime-local input
            pinExpiresAtValue = date.toISOString().slice(0, 16);
        }
        
        this.editForm.patchValue({
            email: user.email,
            firstName: user.firstName,
            lastName: user.lastName,
            zipCode: user.zipCode,
            verified: user.verified,
            systems: this.parseSystemsAccess(user.systems),
            delay: user.delay,
            pin: user.pin,
            pinExpiresAt: pinExpiresAtValue,
            connectionLimit: user.connectionLimit || 0,
            systemDelays: user.systemDelays,
            talkgroupDelays: user.talkgroupDelays,
            userGroupId: user.userGroupId || 0,
            userGroupIds: RdioScannerAdminUsersComponent.normalizeGroupIds(user.userGroupIds, user.userGroupId),
            isGroupAdmin: user.isGroupAdmin || false,
            systemAdmin: user.systemAdmin || false,
            publicApiEnabled: user.publicApiEnabled || false,
            publicApiHealth: !!user.publicApiCapabilities?.health,
            publicApiTranscripts: !!user.publicApiCapabilities?.transcripts,
            publicApiAlertWebhooks: !!user.publicApiCapabilities?.alertWebhooks,
            publicApiAudio: !!user.publicApiCapabilities?.audio,
            systemNoAudioAlertSystemIds: RdioScannerAdminUsersComponent.parseNoAudioAlertIds(user.systemNoAudioAlertSystems),
            apiKeyNoAudioAlertApiKeyIds: RdioScannerAdminUsersComponent.parseNoAudioAlertIds(user.apiKeyNoAudioAlertApiKeys),
            pushSystemNoAudioAlerts: user.pushSystemNoAudioAlerts || false,
            pushApiKeyNoAudioAlerts: user.pushApiKeyNoAudioAlerts || false,
            receiveSystemHealthAlerts: !user.muteSystemHealthAlerts,
            forcePasswordReset: user.forcePasswordReset || false,
            suspended: user.suspended || false,
            stripeCustomerId: user.stripeCustomerId || '',
            stripeSubscriptionId: user.stripeSubscriptionId || '',
            subscriptionStatus: user.subscriptionStatus || ''
        });
        void this.loadPublicApiKeysForUser(user.id);

        // Parse system delays JSON
        this.systemDelayEntries = [];
        try {
            const systemDelaysMap = user.systemDelays ? JSON.parse(user.systemDelays) : {};
            this.systemDelayEntries = Object.keys(systemDelaysMap).map(key => ({
                systemId: parseInt(key),
                delay: systemDelaysMap[key]
            }));
        } catch {
            this.systemDelayEntries = [];
        }

        // Parse talkgroup delays JSON
        this.talkgroupDelayEntries = [];
        try {
            const talkgroupDelaysMap = user.talkgroupDelays ? JSON.parse(user.talkgroupDelays) : {};
            this.talkgroupDelayEntries = Object.keys(talkgroupDelaysMap).map(key => {
                const [systemId, talkgroupId] = key.split(':').map(Number);
                return {
                    systemId,
                    talkgroupId,
                    delay: talkgroupDelaysMap[key]
                };
            });
        } catch {
            this.talkgroupDelayEntries = [];
        }
    }

    cancelEdit(): void {
        this.expandedUser = null;
        this.editingUser = null;
        this.editForm.reset();
        this.regeneratePinRequested = false;
        this.systemDelayEntries = [];
        this.talkgroupDelayEntries = [];
    }

    async saveUser(): Promise<void> {
        if (!this.editingUser || this.editForm.invalid || this.saving) {
            return;
        }

        this.saving = true;
        const formValue = this.editForm.getRawValue();
        const userId = this.editingUser.id;

        const parseNonNegativeInt = (value: any): number => {
            const parsed = Number(value);
            if (!Number.isFinite(parsed) || parsed < 0) {
                return 0;
            }
            return Math.floor(parsed);
        };

        // Convert system delays to JSON map
        const systemDelaysMap: {[key: number]: number} = {};
        this.systemDelayEntries.forEach(entry => {
            if (entry.systemId && entry.delay >= 0) {
                systemDelaysMap[entry.systemId] = entry.delay;
            }
        });
        const systemDelaysJson = Object.keys(systemDelaysMap).length > 0
            ? JSON.stringify(systemDelaysMap)
            : '';

        // Convert talkgroup delays to JSON map
        const talkgroupDelaysMap: {[key: string]: number} = {};
        this.talkgroupDelayEntries.forEach(entry => {
            if (entry.systemId && entry.talkgroupId && entry.delay >= 0) {
                talkgroupDelaysMap[`${entry.systemId}:${entry.talkgroupId}`] = entry.delay;
            }
        });
        const talkgroupDelaysJson = Object.keys(talkgroupDelaysMap).length > 0
            ? JSON.stringify(talkgroupDelaysMap)
            : '';

        // Convert datetime-local string to epoch seconds
        let pinExpiresAtEpoch = 0;
        if (formValue.pinExpiresAt && formValue.pinExpiresAt.trim() !== '') {
            const date = new Date(formValue.pinExpiresAt);
            if (!isNaN(date.getTime())) {
                pinExpiresAtEpoch = Math.floor(date.getTime() / 1000);
            }
        }

        // Serialize systems if it's an object/array, otherwise keep as is
        let systemsValue = formValue.systems || '*';
        if (typeof systemsValue === 'object') {
            systemsValue = JSON.stringify(systemsValue);
        }

        const payload: any = {
            email: formValue.email,
            firstName: formValue.firstName,
            lastName: formValue.lastName,
            zipCode: formValue.zipCode,
            verified: !!formValue.verified,
            systems: systemsValue, // System and talkgroup access
            delay: parseNonNegativeInt(formValue.delay),
            systemDelays: systemDelaysJson,
            talkgroupDelays: talkgroupDelaysJson,
            connectionLimit: parseNonNegativeInt(formValue.connectionLimit),
            pinExpiresAt: pinExpiresAtEpoch,
            userGroupId: parseNonNegativeInt(formValue.userGroupId),
            userGroupIds: RdioScannerAdminUsersComponent.normalizeGroupIds(
                formValue.userGroupIds,
                parseNonNegativeInt(formValue.userGroupId),
            ),
            isGroupAdmin: !!formValue.isGroupAdmin,
            systemAdmin: !!formValue.systemAdmin,
            publicApiEnabled: !!formValue.publicApiEnabled,
            publicApiCapabilities: {
                health: !!formValue.publicApiHealth,
                transcripts: !!formValue.publicApiTranscripts,
                alertWebhooks: !!formValue.publicApiAlertWebhooks,
                audio: !!formValue.publicApiAudio,
            },
            systemNoAudioAlertSystems: RdioScannerAdminUsersComponent.serializeNoAudioAlertIds(formValue.systemNoAudioAlertSystemIds),
            apiKeyNoAudioAlertApiKeys: RdioScannerAdminUsersComponent.serializeNoAudioAlertIds(formValue.apiKeyNoAudioAlertApiKeyIds),
            pushSystemNoAudioAlerts: !!formValue.pushSystemNoAudioAlerts,
            pushApiKeyNoAudioAlerts: !!formValue.pushApiKeyNoAudioAlerts,
            muteSystemHealthAlerts: !formValue.receiveSystemHealthAlerts,
            forcePasswordReset: !!formValue.forcePasswordReset,
            suspended: !!formValue.suspended,
            stripeCustomerId: (formValue.stripeCustomerId ?? '').toString().trim(),
            stripeSubscriptionId: (formValue.stripeSubscriptionId ?? '').toString().trim(),
            subscriptionStatus: (formValue.subscriptionStatus ?? '').toString().trim(),
        };

        console.log('Saving user with payload:', payload);

        if (this.regeneratePinRequested) {
            payload.regeneratePin = true;
        } else if (formValue.pin !== undefined) {
            payload.pin = (formValue.pin ?? '').toString();
        }

        try {
            console.log('Calling updateUser with userId:', userId, 'payload:', payload);
            await this.adminService.updateUser(userId, payload);
            console.log('updateUser succeeded');
            await this.loadUsers(true);

            // loadUsers() reports its own failure and does not throw. Don't claim
            // success on top of a "Failed to load users" error — the save may look
            // applied while the list on screen is stale.
            if (this.error) {
                return;
            }

            const updatedUser = this.users.find(u => u.id === userId);

            // Confirm the reloaded memberships match what we submitted before
            // claiming success — otherwise the change silently did not persist.
            const wanted = RdioScannerAdminUsersComponent.normalizeGroupIds(payload.userGroupIds, payload.userGroupId).slice().sort();
            const got = RdioScannerAdminUsersComponent.normalizeGroupIds(updatedUser?.userGroupIds, updatedUser?.userGroupId).slice().sort();
            if (JSON.stringify(wanted) !== JSON.stringify(got)) {
                this.matSnackBar.open('User saved, but group memberships did not persist as expected. Please reload and try again.', 'Close', {
                    duration: 6000,
                    panelClass: ['error-snackbar']
                });
                this.cancelEdit();
                this.cdr.detectChanges();
                return;
            }
            let message = 'User updated successfully';
            if ((this.regeneratePinRequested || (payload.pin !== undefined && payload.pin.trim() === '')) && updatedUser?.pin) {
                message += ` – new PIN: ${updatedUser.pin}`;
            }

            this.matSnackBar.open(message, 'Close', {
                duration: 4000,
                panelClass: ['success-snackbar']
            });

            this.cancelEdit(); // also clears expandedUser
            this.cdr.detectChanges();
        } catch (error: any) {
            console.error('Failed to update user:', error);
            const errorMessage = error?.error?.error || error?.error?.message || error?.message || 'Failed to update user';
            this.matSnackBar.open('Failed to update user: ' + errorMessage, 'Close', {
                duration: 5000,
                panelClass: ['error-snackbar']
            });
        } finally {
            this.saving = false;
            this.regeneratePinRequested = false;
        }
    }

    requestPinRegeneration(): void {
        this.regeneratePinRequested = true;
        this.editForm.get('pin')?.setValue('');
        this.matSnackBar.open('A new PIN will be generated when you save this user.', 'Close', {
            duration: 3000
        });
    }

    async loadPresence(user: User): Promise<void> {
        this.presenceForUserId = user.id;
        this.presenceVisits = [];
        this.presenceLoading = true;
        try {
            const visits = await this.adminService.getUserPresence(user.id);
            if (this.presenceForUserId === user.id) {
                this.presenceVisits = visits;
            }
        } catch {
            if (this.presenceForUserId === user.id) {
                this.presenceVisits = [];
            }
        } finally {
            if (this.presenceForUserId === user.id) {
                this.presenceLoading = false;
                this.cdr.detectChanges();
            }
        }
    }

    kindLabel(kind?: string): string {
        if (kind === 'mobile') return 'Mobile';
        if (kind === 'web') return 'Web';
        return kind || 'Unknown';
    }

    presenceHint(user: User): string {
        const when = user.lastSeenAt ? this.formatUnix(user.lastSeenAt) : '';
        const how = [user.lastSeenHow, user.lastSeenAuth].filter(Boolean).join(', ');
        return [how, when].filter(Boolean).join(' · ');
    }

    visitHow(visit: ListenerVisit): string {
        const how: Record<string, string> = {
            page: 'Opened the page',
            scanner: 'Connected',
            'signed-in': 'Signed in',
            login: 'Sign-in attempt',
        };
        const auth: Record<string, string> = {
            password: 'password',
            pin: 'PIN',
            'expired-pin': 'expired PIN',
            'bad-password': 'wrong password',
            'unknown-email': 'unknown email',
            suspended: 'suspended',
            unverified: 'email not verified',
            'not-group-admin': 'not a group admin',
            'group-admin': 'group admin',
            'connection-limit': 'connection limit',
        };
        const left = how[visit.how] || visit.how || 'Visit';
        const right = auth[visit.authNote] || visit.authNote;
        const hits = visit.hits > 1 ? `${visit.hits} loads` : '';
        return [left, right, hits].filter(Boolean).join(' · ');
    }

    formatUnix(seconds: number): string {
        if (!seconds) return '';
        const date = new Date(seconds * 1000);
        if (isNaN(date.getTime()) || date.getFullYear() < 1970) return '';
        return date.toLocaleString();
    }

    formatDate(dateString: string): string {
        if (!dateString) return 'Never';

        if (dateString === 'User has not logged in' || dateString === 'Never') {
            return 'Never';
        }

        const date = new Date(dateString);

        // Guard against NaN (unparseable string) or Go zero-time (year 0001)
        if (isNaN(date.getTime()) || date.getFullYear() < 1970) {
            return 'Never';
        }

        return date.toLocaleString();
    }

    getVerificationStatus(user: User): string {
        return user.verified ? 'Verified' : 'Pending';
    }

    getVerificationStatusColor(user: User): string {
        return user.verified ? 'primary' : 'warn';
    }

    formatPinExpiration(value: number): string {
        if (!value) {
            return 'No expiration';
        }

        return new Date(value * 1000).toLocaleString();
    }

    getConnectionLimitLabel(limit: number): string {
        if (!limit) {
            return 'Unlimited';
        }

        return `${limit} concurrent connection${limit === 1 ? '' : 's'}`;
    }

    getGroupName(userOrGroupId?: User | number): string | null {
        if (userOrGroupId == null) {
            return null;
        }
        if (typeof userOrGroupId === 'object') {
            // Prefer resolving from the current primary id so a stale
            // userGroupName from the list payload cannot hide a just-saved change.
            const fromId = this.getGroupName(userOrGroupId.userGroupId);
            if (fromId) {
                return fromId;
            }
            const fromApi = (userOrGroupId.userGroupName || '').trim();
            return fromApi || null;
        }
        if (!userOrGroupId || userOrGroupId === 0) {
            return null;
        }
        const group = this.availableGroups.find(g => g.id === userOrGroupId);
        return group ? group.name : null;
    }

    openTransferDialog(user: User): void {
        const dialogRef = this.matDialog.open(TransferUserDialogComponent, {
            width: '500px',
            data: { 
                user: user,
                groups: this.availableGroups,
                currentGroupId: user.userGroupId || 0
            }
        });

        dialogRef.afterClosed().subscribe(result => {
            if (result && result.groupId) {
                this.transferUser(user.id, result.groupId);
            }
        });
    }

    transferUser(userId: number, toGroupId: number): void {
        this.http.post('/api/admin/users/transfer', 
            { userId, toGroupId }, 
            { headers: this.adminService.getAuthHeaders() }
        ).subscribe({
            next: () => {
                this.matSnackBar.open('User transferred successfully', 'Close', { duration: 3000 });
                this.loadUsers(true);
            },
            error: (error) => {
                console.error('Failed to transfer user:', error);
                this.matSnackBar.open(error.error?.message || 'Failed to transfer user', 'Close', { duration: 3000 });
            }
        });
    }

    // Search and pagination methods
    onSearchChange(): void {
        this.pageIndex = 0; // Reset to first page when search changes
        this.clearSelection();
        this.applyFilter();
    }

    onFiltersChange(): void {
        this.pageIndex = 0;
        this.clearSelection();
        this.applyFilter();
    }

    get hasActiveFilters(): boolean {
        return !!(this.searchText?.trim()
            || this.groupFilter
            || this.subscriptionFilter
            || this.statusFilter);
    }

    clearSearch(): void {
        this.searchText = '';
        this.onSearchChange();
    }

    clearFilters(): void {
        this.searchText = '';
        this.groupFilter = '';
        this.subscriptionFilter = '';
        this.statusFilter = '';
        this.onFiltersChange();
    }

    private matchesSubscriptionFilter(user: User): boolean {
        const status = (user.subscriptionStatus || '').toLowerCase();
        switch (this.subscriptionFilter) {
            case 'active':
                return status === 'active' || status === 'trialing';
            case 'trialing':
                return status === 'trialing';
            case 'problem':
                // Keep Problem distinct from Canceled: include incomplete billing
                // states here; canceled users are filtered via the Canceled option.
                return status === 'past_due' || status === 'unpaid'
                    || status === 'incomplete' || status === 'incomplete_expired';
            case 'canceled':
                return status === 'canceled' || status === 'cancelled';
            case 'none':
                return !status;
            default:
                return true;
        }
    }

    private matchesStatusFilter(user: User): boolean {
        switch (this.statusFilter) {
            case 'pin_expired':
                return this.isPinExpired(user);
            case 'account_expired':
                return this.isAccountExpired(user);
            case 'suspended':
                return !!user.suspended;
            case 'verified':
                return !!user.verified;
            case 'unverified':
                return !user.verified;
            default:
                return true;
        }
    }

    /** True when the listener PIN expiration timestamp is in the past. */
    isPinExpired(user: User): boolean {
        if (user?.pinExpired) {
            return true;
        }
        const expiresAt = Number(user?.pinExpiresAt) || 0;
        return expiresAt > 0 && Math.floor(Date.now() / 1000) > expiresAt;
    }

    /** True when the account expiration timestamp is in the past. */
    isAccountExpired(user: User): boolean {
        const expiresAt = Number(user?.accountExpiresAt) || 0;
        return expiresAt > 0 && Math.floor(Date.now() / 1000) > expiresAt;
    }

    isSubscriptionOk(status: string): boolean {
        const s = (status || '').toLowerCase();
        return s === 'active' || s === 'trialing';
    }

    isSubscriptionProblem(status: string): boolean {
        const s = (status || '').toLowerCase();
        return s === 'past_due' || s === 'unpaid'
            || s === 'canceled' || s === 'cancelled'
            || s === 'incomplete_expired';
    }

    isSubscriptionWarn(status: string): boolean {
        const s = (status || '').toLowerCase();
        return s === 'incomplete' || s === 'paused';
    }

    formatSubscriptionStatus(status: string): string {
        const s = (status || '').trim();
        if (!s) {
            return '';
        }
        return s.replace(/_/g, ' ').replace(/\b\w/g, (c) => c.toUpperCase());
    }

    private matchesGroupFilter(user: User): boolean {
        if (!this.groupFilter) {
            return true;
        }
        if (this.groupFilter === 'none') {
            return !user.userGroupId;
        }
        return user.userGroupId === Number(this.groupFilter);
    }

    applyFilter(): void {
        const searchLower = this.searchText?.trim().toLowerCase() || '';

        this.filteredUsers = this.users.filter(user => {
            if (searchLower) {
                const fullName = `${user.firstName} ${user.lastName}`.toLowerCase();
                const email = (user.email || '').toLowerCase();
                const groupName = this.getGroupName(user)?.toLowerCase() || '';
                if (!fullName.includes(searchLower)
                    && !email.includes(searchLower)
                    && !groupName.includes(searchLower)) {
                    return false;
                }
            }

            return this.matchesGroupFilter(user)
                && this.matchesSubscriptionFilter(user)
                && this.matchesStatusFilter(user);
        });

        this.updatePaginatedUsers();
    }

    updatePaginatedUsers(): void {
        const startIndex = this.pageIndex * this.pageSize;
        const endIndex = startIndex + this.pageSize;
        this.paginatedUsers = this.filteredUsers.slice(startIndex, endIndex);
    }

    onPageChange(event: PageEvent): void {
        this.pageIndex = event.pageIndex;
        this.pageSize = event.pageSize;
        this.updatePaginatedUsers();
    }

    sendTestPush(user: User): void {
        this.http.post(`/api/admin/users/${user.id}/test-push`, {}, { headers: this.adminService.getAuthHeaders() }).subscribe({
            next: (response: any) => {
                this.matSnackBar.open(`Test push notification sent to ${user.email}`, 'Close', {
                    duration: 3000,
                    panelClass: ['success-snackbar']
                });
            },
            error: (error) => {
                console.error('Failed to send test push:', error);
                const message = error.error?.error || error.error?.message || 'Failed to send test push notification';
                this.matSnackBar.open(message, 'Close', {
                    duration: 5000,
                    panelClass: ['error-snackbar']
                });
            }
        });
    }

    copyMobileSetupLink(user: User): void {
        this.http.post<{ url: string }>(`/api/admin/users/${user.id}/mobile-setup-link`, {}, { headers: this.adminService.getAuthHeaders() }).subscribe({
            next: async (response) => {
                if (await copyText(response.url)) {
                    this.matSnackBar.open(`App setup link for ${user.email} copied. It works once, with their password; any earlier link stops working.`, 'Close', {
                        duration: 8000,
                        panelClass: ['success-snackbar']
                    });
                } else {
                    window.prompt('Copy this app setup link:', response.url);
                }
            },
            error: (error) => {
                const message = error.error?.error || error.error?.message || 'Failed to create app setup link';
                this.matSnackBar.open(message, 'Close', {
                    duration: 5000,
                    panelClass: ['error-snackbar']
                });
            }
        });
    }

    get limited(): boolean {
        return this.adminService.limited;
    }

    can(permission: string): boolean {
        return this.adminService.can(permission);
    }

    async editAdminRole(user: User): Promise<void> {
        const fail = (error: any) => this.matSnackBar.open(error?.error?.error || 'Failed to update admin role', 'Close', {
            duration: 5000,
            panelClass: ['error-snackbar']
        });
        try {
            const [current, catalog] = await Promise.all([
                this.adminService.getUserAdminRole(user.id),
                this.adminService.getAdminRoles(),
            ]);
            const data: AdminRoleDialogData = {
                email: user.email,
                roleId: current.roleId,
                systemAdmin: current.systemAdmin,
                roles: catalog.roles,
            };
            this.matDialog.open(AdminRoleDialogComponent, { data, width: '440px' }).afterClosed().subscribe(async (roleId?: number) => {
                if (roleId === undefined) {
                    return;
                }
                try {
                    await this.adminService.setUserAdminRole(user.id, roleId);
                    const role = catalog.roles.find(r => r.id === roleId);
                    this.matSnackBar.open(
                        role ? `${user.email} now has the ${role.name} role.` : `${user.email} no longer has admin access.`,
                        'Close',
                        { duration: 5000, panelClass: ['success-snackbar'] }
                    );
                } catch (error) {
                    fail(error);
                }
            });
        } catch (error) {
            fail(error);
        }
    }

    editDelayModeration(user: User): void {
        const url = `/api/admin/users/${user.id}/delay-moderation`;
        const headers = this.adminService.getAuthHeaders();
        const fail = (error: any) => this.matSnackBar.open(error.error?.error || 'Failed to update delay moderation', 'Close', {
            duration: 5000,
            panelClass: ['error-snackbar']
        });
        this.http.get<{ scope: string[] }>(url, { headers }).subscribe({
            next: (current) => {
                const data: DelayModerationDialogData = {
                    email: user.email,
                    scope: current.scope || [],
                    systems: this.systems,
                    defaultDelay: this.defaultSystemDelay,
                };
                this.matDialog.open(DelayModerationDialogComponent, { data, width: '520px' }).afterClosed().subscribe((scope?: string[]) => {
                    if (!scope) {
                        return;
                    }
                    this.http.put<{ scope: string[] }>(url, { scope }, { headers }).subscribe({
                        next: (saved) => this.matSnackBar.open(
                            saved.scope.length > 0
                                ? `${user.email} can now moderate delayed calls.`
                                : `${user.email} is no longer a delay moderator.`,
                            'Close',
                            { duration: 5000, panelClass: ['success-snackbar'] }
                        ),
                        error: fail,
                    });
                });
            },
            error: fail,
        });
    }

    deleteDeviceToken(userId: number, tokenId: number): void {
        if (!confirm('Are you sure you want to delete this device token? The user will need to re-register their device.')) {
            return;
        }

        this.saving = true;
        this.http.delete(`/api/admin/users/${userId}/device-tokens/${tokenId}`, { headers: this.adminService.getAuthHeaders() }).subscribe({
            next: () => {
                this.saving = false;
                this.matSnackBar.open('Device token deleted successfully', 'Close', {
                    duration: 3000,
                    panelClass: ['success-snackbar']
                });
                this.loadUsers(true); // Reload to update token list
            },
            error: (error) => {
                this.saving = false;
                console.error('Failed to delete device token:', error);
                const message = error.error?.error || error.error?.message || 'Failed to delete device token';
                this.matSnackBar.open(message, 'Close', {
                    duration: 5000,
                    panelClass: ['error-snackbar']
                });
            }
        });
    }

    async loadPublicApiKeysForUser(userId: number): Promise<void> {
        if (this.limited) {
            this.publicApiKeysForEdit = [];
            return;
        }
        this.publicApiKeysLoading = true;
        this.publicApiKeysForEdit = [];
        try {
            const keys = await this.adminService.listPublicApiKeys();
            this.publicApiKeysForEdit = (keys || [])
                .filter((k: any) => Number(k.userId) === Number(userId))
                .map((k: any) => ({
                    id: Number(k.id),
                    name: k.name || '',
                    keyPrefix: k.keyPrefix || '',
                    lastUsedAt: Number(k.lastUsedAt) || 0,
                    requestCount: Number(k.requestCount) || 0,
                    disabled: !!k.disabled,
                }));
        } catch (err) {
            console.error('Failed to load public API keys', err);
        } finally {
            this.publicApiKeysLoading = false;
            this.cdr.detectChanges();
        }
    }

    async disablePublicApiKey(keyId: number): Promise<void> {
        if (!confirm('Disable this public API key? The user will need to mint a new one.')) {
            return;
        }
        try {
            await this.adminService.disablePublicApiKey(keyId);
            this.matSnackBar.open('API key disabled', 'Close', { duration: 3000 });
            if (this.editingUser) {
                await this.loadPublicApiKeysForUser(this.editingUser.id);
            }
        } catch (err: any) {
            this.matSnackBar.open(err?.error?.error || 'Failed to disable key', 'Close', { duration: 5000 });
        }
    }

    formatPublicApiLastUsed(ts: number): string {
        if (!ts || ts <= 0) {
            return 'Never';
        }
        const ms = ts > 1e12 ? ts : ts * 1000;
        return new Date(ms).toLocaleString();
    }
}
