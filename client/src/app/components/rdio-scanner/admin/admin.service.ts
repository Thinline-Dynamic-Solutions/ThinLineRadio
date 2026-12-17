/*
 * *****************************************************************************
 * Copyright (C) 2019-2024 Chrystian Huot <chrystian@huot.qc.ca>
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

import { HttpClient, HttpErrorResponse, HttpHeaders } from '@angular/common/http';
import { EventEmitter, Injectable, OnDestroy } from '@angular/core';
import { AbstractControl, FormArray, FormBuilder, FormGroup, ValidationErrors, ValidatorFn, Validators } from '@angular/forms';
import { MatSnackBar } from '@angular/material/snack-bar';
import { firstValueFrom, timer, timeout, Observable, race } from 'rxjs';
import { AppUpdateService } from '../../../shared/update/update.service';
import { RdioScannerToneSet } from '../rdio-scanner';
import type { TranscriptConfig } from './config/transcript-parser/transcript-parser.types';
import type {
    IncidentMappingConfig,
    MappingBoundaryImportStatus,
    MappingBoundaryStats,
    MappingCounty,
    MappingDataResponse,
    MappingDiagnosticsResponse,
    MappingIntegrationConfig,
    MappingToneSetLocationApply,
    MappingToneSetLocationApplyResult,
    MappingToneSetLocationList,
    MappingToneSetLocationSuggestResult,
    MappingTalkgroupLocationApply,
    MappingTalkgroupLocationApplyResult,
    MappingTalkgroupLocationList,
    MappingTalkgroupLocationSuggestResult,
} from '../mapping/mapping.types';

/** One state in ThinLine 911's place list: code, name, counties, cities. */
export interface T911PlaceState {
    c: string;
    n: string;
    co: string[];
    ci: string[];
}

/** Align duplicate-detection ms values with admin form validators (min 100 / 1000). */
function normalizedDuplicateTimestampWindowMs(value: unknown): number {
    const n = typeof value === 'number' ? value : parseFloat(String(value ?? ''));
    if (!Number.isFinite(n)) {
        return 800;
    }
    const r = Math.round(n);
    if (r < 100) {
        return 800;
    }
    if (r > 30000) {
        return 30000;
    }
    return r;
}

function normalizedDuplicateRadioTimestampWindowMs(value: unknown): number {
    const n = typeof value === 'number' ? value : parseFloat(String(value ?? ''));
    if (!Number.isFinite(n)) {
        return 1200;
    }
    const r = Math.round(n);
    if (r === 0) {
        return 0; // disabled
    }
    if (r < 100) {
        return 1200;
    }
    if (r > 30000) {
        return 30000;
    }
    return r;
}

function normalizedDuplicateDetectionTimeFrameMs(value: unknown): number {
    const n = typeof value === 'number' ? value : parseFloat(String(value ?? ''));
    if (!Number.isFinite(n)) {
        return 30000;
    }
    const r = Math.round(n);
    if (r < 1000) {
        return 30000;
    }
    return r;
}

export interface Alert {
    begin: number;
    end: number;
    frequency: number;
    type: OscillatorType;
}

export interface Alerts {
    [key: string]: Alert[];
}

export interface CopilotMessage {
    role: 'user' | 'assistant';
    content: string;
    tools?: CopilotToolEvent[];
    pending?: CopilotPendingAction[];
    decided?: 'approved' | 'rejected';
}

export interface CopilotToolEvent {
    name: string;
    summary?: string;
    status: 'running' | 'done';
}

/** A change the assistant queued; nothing runs until the admin approves it. */
export interface CopilotPendingAction {
    id: string;
    tool: string;
    title: string;
    detail?: string;
    dangerous?: boolean;
}

/** Server-side conversation including tool calls; passed back unchanged each turn. */
export type CopilotTranscriptMessage = Record<string, unknown>;

export interface CopilotTurnRequest {
    transcript: CopilotTranscriptMessage[];
    message?: string;
    approve?: string[];
    reject?: string[];
    autoApprove?: boolean;
}

export interface CopilotStreamEvent {
    type: 'status' | 'tool_start' | 'tool_end' | 'confirm' | 'message' | 'done' | 'error' | 'ping';
    message?: string;
    tool?: string;
    summary?: string;
    role?: string;
    content?: string;
    toolsUsed?: string[];
    error?: string;
    needsConfirm?: boolean;
    pending?: CopilotPendingAction[];
    transcript?: CopilotTranscriptMessage[];
}

export interface CopilotChatResponse {
    message: CopilotMessage;
    toolsUsed?: string[];
    pending?: CopilotPendingAction[];
    transcript?: CopilotTranscriptMessage[];
    error?: string;
}

export interface AdminSession {
    systemAdmin: boolean;
    actor?: string;
    role?: string;
    permissions: string[];
}

export interface AdminPermission {
    key: string;
    label: string;
    group: string;
}

export interface AdminRole {
    id: number;
    name: string;
    permissions: string[];
    members?: number;
}

export interface AdminEvent {
    authenticated?: boolean;
    session?: AdminSession;
    config?: Config;
    docker?: boolean;
    passwordNeedChange?: boolean;
    libraryTalkgroupsUpdated?: {
        libraryId: number;
    };
    libraryListChanged?: {
        action: 'create' | 'update' | 'delete';
        library: any;
    };
}

export interface Apikey {
    id?: string;
    disabled?: boolean;
    ident?: string;
    key?: string;
    order?: number;
    lastCallAt?: number;
    noAudioAlertsEnabled?: boolean;
    noAudioThresholdMinutes?: number;
    purpose?: 'upload' | 'site';
    systems?: {
        id: number;
        talkgroups: number[] | '*';
    }[] | number[] | '*';
}

export interface User {
    id?: number;
    email?: string;
    firstName?: string;
    lastName?: string;
    password?: string;
    pin?: string;
    verified?: boolean;
    systemAdmin?: boolean;
    pushSystemNoAudioAlerts?: boolean;
    pushApiKeyNoAudioAlerts?: boolean;
    muteSystemHealthAlerts?: boolean;
    systemNoAudioAlertSystems?: string;
    apiKeyNoAudioAlertApiKeys?: string;
    forcePasswordReset?: boolean;
    suspended?: boolean;
    isGroupAdmin?: boolean;
    userGroupId?: number;
    userGroupIds?: number[];
    connectionLimit?: number;
    delay?: number;
    zipCode?: string;
    accountExpiresAt?: string;
    pinExpiresAt?: string;
    lastLogin?: string;
    lastLoginAt?: number;
    lastSeenIp?: string;
    lastSeenKind?: string;
    lastSeenHow?: string;
    lastSeenAuth?: string;
    lastSeenAt?: number;
    createdAt?: string;
    stripeCustomerId?: string;
    stripeSubscriptionId?: string;
    subscriptionStatus?: string;
    settings?: any;
    systems?: any[];
    systemDelays?: any[];
    talkgroupDelays?: any[];
}

export interface KeywordList {
    id?: number;
    label?: string;
    description?: string;
    keywords?: string[];
    order?: number;
    createdAt?: number;
}

export interface CallNature {
    id?: number;
    label: string;
    phrases?: string[];
    enabled?: boolean;
    order?: number;
    expireMinutes?: number;
    createdAt?: number;
    source?: 'catalog' | 'local' | string;
    /** Incident severity set by the admin; empty = automatic (see effectiveSeverity). */
    severity?: '' | 'high' | 'moderate' | 'low' | string;
    /** Severity in effect: the admin value, or the built-in default for this label. */
    effectiveSeverity?: 'high' | 'moderate' | 'low' | string;
}

export interface CallNatureCatalogSync {
    version: string;
    added: number;
    updated: number;
    removed: number;
    keptLocal: number;
}

export interface CallNaturePhraseSuggestion {
    candidateId: number;
    label: string;
    phrase: string;
    sightings: number;
    sampleCallIds?: number[];
    firstSeenAt?: number;
    lastSeenAt?: number;
    ready?: boolean;
}

export interface CallNaturePhraseLearnStatus {
    enabled: boolean;
    minSightings: number;
    pendingReady: number;
    pendingAll: number;
}

export interface CallNaturePhraseSuggestionsResponse {
    status: CallNaturePhraseLearnStatus;
    suggestions: CallNaturePhraseSuggestion[];
}

export interface CallNaturePhraseScanResponse {
    callsScanned: number;
    callsWithNature: number;
    candidatesTouched: number;
    readyCount: number;
    lookbackHours: number;
    minSightings: number;
    suggestions: CallNaturePhraseSuggestion[];
    message?: string;
}

export interface UserGroupFeatures {
    liveFeed?: boolean;
    replay?: boolean;
    channels?: boolean;
    alerts?: boolean;
    transcripts?: boolean;
    stats?: boolean;
    map?: boolean;
    settings?: boolean;
    alertsSideRail?: boolean;
}

export interface UserGroup {
    id?: number;
    name?: string;
    description?: string;
    connectionLimit?: number;
    delay?: number;
    maxUsers?: number;
    allowAddExistingUsers?: boolean;
    /** When true, new systems/talkgroups are auto-granted (wildcards) and clients default them on. */
    autoEnableNewTalkgroups?: boolean;
    isPublicRegistration?: boolean;
    /** Anonymous live access for this group's systems/features without signup. */
    isFreeGroup?: boolean;
    /** Members are not covered by server-wide ad-free; the mobile app shows them ads. */
    adFreeExcluded?: boolean;
    /** Fallback tier: members leave it while they hold a paid tier and return when none are left. */
    replacedByPaid?: boolean;
    features?: UserGroupFeatures;
    billingEnabled?: boolean;
    billingMode?: string;
    stripePriceId?: string;
    pricingOptions?: any;
    collectSalesTax?: boolean;
    taxMode?: string;
    stripeTaxRateId?: string;
    createdAt?: string | number;
    systemAccess?: any[] | string;
    systemDelays?: any[] | string;
    talkgroupDelays?: any[] | string;
}

export interface ConfigImportSummaryItem {
    key: string;
    label: string;
    expected: number;
    imported: number;
    ok: boolean;
}

export interface SaveSystemResult {
    systems: any[];
    accessWarnings: string[];
    error?: string;
    /** Set when the save would remove talkgroups; resend with confirmRemoveTalkgroups equal to this. */
    removeTalkgroups?: number;
    /** Removed talkgroups kept until their calls are deleted in the background. */
    pendingTalkgroupRemovals?: number;
}

export interface SaveConfigResult {
    config: Config;
    importSummary?: ConfigImportSummaryItem[];
    importSummaryMessage?: string;
}

export interface Config {
    apikeys?: Apikey[];
    branding?: string;
    dirwatch?: Dirwatch[];
    downstreams?: Downstream[];
    groups?: Group[];
    options?: Options;
    systems?: System[];
    tags?: Tag[];
    users?: User[];
    userGroups?: UserGroup[];
    keywordLists?: KeywordList[];
    version?: string;
}

export interface Dirwatch {
    id?: string;
    delay?: number;
    deleteAfter?: boolean;
    directory?: string;
    disabled?: boolean;
    extension?: string;
    frequency?: number;
    mask?: string;
    order?: number;
    siteId?: number;
    systemId?: number;
    talkgroupId?: number;
    type?: string;
}

export interface Downstream {
    id?: string;
    apikey?: string;
    disabled?: boolean;
    name?: string;
    order?: number;
    systems?: {
        id?: number;
        id_as?: number;
        talkgroups?: {
            id: number;
            id_as?: number;
        }[] | number[] | '*';
    }[] | number[] | '*';
    url?: string;
}

export interface Group {
    id?: number;
    alert?: string;
    label?: string;
    led?: string;
    order?: number;
}

export interface Log {
    id?: number;
    dateTime: Date;
    level: 'error' | 'info' | 'warn' | string;
    category?: string;
    message: string;
}

export interface LogCategory {
    key: string;
    label: string;
}

export interface LogsQuery {
    count: number;
    dateStart: Date;
    dateStop: Date;
    options: LogsQueryOptions;
    logs: Log[];
}

export interface LogsQueryOptions {
    categories?: string[];
    date?: Date;
    level?: 'error' | 'info' | 'warn';
    limit: number;
    offset: number;
    search?: string;
    sort: number;
}

export interface CallSearchResult {
    id: number;
    dateTime: Date;
    system: number;
    talkgroup: number;
    frequency?: number;
    source?: number;
    site?: number;
}

export interface CallsQuery {
    count: number;
    hasMore: boolean;
    dateStart: Date;
    dateStop: Date;
    options: CallsQueryOptions;
    results: CallSearchResult[];
}

export interface CallsQueryOptions {
    date?: string | Date;
    group?: string;
    limit: number;
    offset: number;
    sort: number;
    system?: number;
    tag?: string;
    talkgroup?: number;
}

export interface FsBrowseEntry {
    name: string;
    path: string;
    isDir: boolean;
}

export interface FsBrowseResponse {
    path: string;
    parent?: string;
    baseDir?: string;
    os?: string;
    entries: FsBrowseEntry[];
    error?: string;
}

export interface Options {
	audioConversion?: 0 | 1 | 2 | 3;
	autoPopulate?: boolean;
	branding?: string;
	uiAccentColor?: string;
	defaultSystemDelay?: number;
	disableDuplicateDetection?: boolean;
	duplicateDetectionTimeFrame?: number;
	duplicateTimestampWindow?: number;
	duplicateRadioTimestampWindow?: number;
	audioFingerprintEnabled?: boolean;
	audioFingerprintThreshold?: number;
	audioFingerprintTimeFrame?: number;
	email?: string;
	keypadBeeps?: string;
	maxClients?: number;
	playbackGoesLive?: boolean;
	pruneDays?: number;
	pruneTime?: string;
	timeZone?: string;
	showListenersCount?: boolean;
	sortTalkgroups?: boolean;
	time12hFormat?: boolean;
    radioReferenceEnabled?: boolean;
    radioReferenceUsername?: string;
    radioReferencePassword?: string;
    radioReferenceAPIKey?: string;
    userRegistrationEnabled?: boolean;
    /** When true, listeners must authenticate with a PIN before listening. */
    requireListenerSignIn?: boolean;
    /** When true, scanner visits (IP, browser, referrer) are stored for the admin listener views. */
    recordListenerVisits?: boolean;
    publicRegistrationEnabled?: boolean;
    publicRegistrationMode?: string;
    emailVerificationRequired?: boolean;
    stripePaywallEnabled?: boolean;
    stripeAllowPromotionCodes?: boolean;
    stripeCollectReferral?: boolean;
    emailServiceEnabled?: boolean;
    emailProvider?: string;
    emailSmtpFromEmail?: string;
    emailSmtpFromName?: string;
    emailSendGridApiKey?: string;
    emailMailgunApiKey?: string;
    emailMailgunDomain?: string;
    emailMailgunApiBase?: string;
    emailSmtpHost?: string;
    emailSmtpPort?: number;
    emailSmtpUsername?: string;
    emailSmtpPassword?: string;
    emailSmtpUseTLS?: boolean;
    emailSmtpSkipVerify?: boolean;
    emailLogoFilename?: string;
    emailLogoBorderRadius?: string;
    faviconFilename?: string;
    stripePublishableKey?: string;
    stripeSecretKey?: string;
    stripeWebhookSecret?: string;
    /** Optional Stripe Customer Portal configuration id (bpc_…). */
    stripeBillingPortalConfigurationId?: string;
    stripeGracePeriodDays?: number;
    baseUrl?: string;
    transcriptionEnabled?: boolean;
    transcriptionEnhancement?: boolean;
        transcriptionConfig?: {
        enabled?: boolean;
        provider?: string;
        backupProvider?: string;
        language?: string;
        prompt?: string;
        workerPoolSize?: number;
        minCallDuration?: number;
        /** When true, transcribe every call on every system (except excluded talkgroups). */
        transcribeAllCalls?: boolean;
        whisperAPIURL?: string;
        whisperAPIKey?: string;
        whisperAPIModel?: string;
        azureKey?: string;
        azureRegion?: string;
        googleAPIKey?: string;
        googleCredentials?: string;
        geminiAPIKey?: string;
        geminiModel?: string;
        assemblyAIKey?: string;
        assemblyAISpeechModel?: string;
        assemblyAIWordBoost?: string[];
        cloudflareAccountID?: string;
        cloudflareAPIToken?: string;
        cloudflareModel?: string;
        hallucinationPatterns?: string[];
        hallucinationDetectionMode?: string;
        hallucinationMinOccurrences?: number;
        hallucinationConfidenceThreshold?: number;
        timeoutSeconds?: number;
        collectorURL?: string;
        collectorAPIKey?: string;
        profanityFilterEnabled?: boolean;
        profanityFilterExtraWords?: string[];
    };
    alertRetentionDays?: number;
    systemHealthAlertsEnabled?: boolean;
    transcriptionFailureAlertsEnabled?: boolean;
    transcriptionFailureThreshold?: number;
    transcriptionFailureTimeWindow?: number;
    transcriptionFailureRepeatMinutes?: number;
    toneDetectionAlertsEnabled?: boolean;
    toneDetectionIssueThreshold?: number;
    toneDetectionTimeWindow?: number;
    toneDetectionRepeatMinutes?: number;
    noAudioAlertsEnabled?: boolean;
    noAudioThresholdMinutes?: number;
    noAudioMultiplier?: number;
    noAudioHistoricalDataDays?: number;
    noAudioTimeWindow?: number;
    noAudioRepeatMinutes?: number;
    relayServerURL?: string;
    relayServerAPIKey?: string;
  audioEncryptionEnabled?: boolean;
  maxDownloadsPerWindow?: number;
  downloadWindowMinutes?: number;
    adminLocalhostOnly?: boolean;
    adminPasswordLoginDisabled?: boolean;
    adminAllowedIPs?: string;
    configSyncEnabled?: boolean;
    configSyncPath?: string;
    configSyncFileName?: string;
    turnstileEnabled?: boolean;
    turnstileSiteKey?: string;
    turnstileSecretKey?: string;
    // Centralized Management Integration
    centralManagementEnabled?: boolean;
    centralManagementURL?: string;
    centralManagementAPIKey?: string;
    centralManagementServerName?: string;
    centralManagementServerID?: string;
    /** Word lists for transcript unit/channel parsing (full admin config includes this). */
    transcriptParserConfig?: TranscriptConfig;
    openAIIntegration?: OpenAIIntegration;
    audioStorage?: AudioStorageOptions;
    autoLearnToneSetConfig?: AutoLearnToneSetConfig;
}

export interface AudioStorageOptions {
    mode?: 'database' | 'filesystem' | 's3';
    path?: string;
    s3Endpoint?: string;
    s3Region?: string;
    s3Bucket?: string;
    s3Prefix?: string;
    s3AccessKey?: string;
    s3SecretKey?: string;
    s3PathStyle?: boolean;
    s3CacheMB?: number;
}

export interface AudioMigrationStatus {
    running: boolean;
    phase: '' | 'counting' | 'moving' | 'vacuum' | 'done' | 'cancelled' | 'failed';
    target: string;
    total: number;
    moved: number;
    failed: number;
    lastError?: string;
    startedAt?: number;
    finishedAt?: number;
}

export interface AudioStorageStatus {
    mode: string;
    filesystemRoot: string;
    filesystemFreeBytes?: number;
    filesystemTotalBytes?: number;
    callsTableBytes?: number;
    counts?: { database: number; filesystem: number; s3: number };
    migration: AudioMigrationStatus;
}

export interface AudioStorageTestResult {
    ok: boolean;
    error?: string;
    writeMs?: number;
    readMs?: number;
}

export interface OpenAIIntegration {
    apiKey?: string;
    baseUrl?: string;
    /** Chat model for tone/unit auto-learn naming (default gpt-5.4-mini). */
    model?: string;
    /** Admin Assistant model; empty uses model. */
    assistantModel?: string;
}

export interface OpenAIChatModelOption {
    id: string;
    label: string;
    inputPerM: number;
    outputPerM: number;
    estPerNamingUSD: number;
}

export const OPENAI_CHAT_MODEL_OPTIONS: OpenAIChatModelOption[] = [
    { id: 'gpt-5.4-mini', label: 'GPT-5.4 mini (recommended)', inputPerM: 0.75, outputPerM: 4.50, estPerNamingUSD: 0.002 },
    { id: 'gpt-4o-mini', label: 'GPT-4o mini (lowest cost)', inputPerM: 0.15, outputPerM: 0.60, estPerNamingUSD: 0.0004 },
    { id: 'gpt-4o', label: 'GPT-4o (highest quality)', inputPerM: 2.50, outputPerM: 10.00, estPerNamingUSD: 0.006 },
];

export interface AutoLearnToneSetConfig {
    aToneMinDuration?: number;
    aToneMaxDuration?: number;
    bToneMinDuration?: number;
    bToneMaxDuration?: number;
    longToneMinDuration?: number;
    longToneMaxDuration?: number;
    callsRequired?: number;
    frequencyToleranceHz?: number;
    /** @deprecated migrated to openAIIntegration */
    openAIAPIKey?: string;
    /** @deprecated migrated to openAIIntegration */
    openAIAPIURL?: string;
}

export interface ToneImportResponse {
    format: string;
    count: number;
    toneSets: RdioScannerToneSet[];
    warnings?: string[];
}

export interface ToneHistorySampleCall {
    callId: number;
    transcript: string;
}

export interface ToneHistorySuggestion {
    patternType: string;
    patternDesc: string;
    callCount: number;
    callIds: number[];
    label: string;
    toneSet: RdioScannerToneSet;
    samples?: ToneHistorySampleCall[];
}

export interface ToneHistoryPartialPattern {
    patternType?: string;
    patternDesc: string;
    callCount: number;
    callIds?: number[];
    label?: string;
    toneSet?: RdioScannerToneSet;
    samples?: ToneHistorySampleCall[];
}

export interface ToneSetRecentCall {
    callId: number;
    timestamp: number;
    transcript: string;
    alertSummary?: string;
}

export interface ToneHistoryAnalyzeResponse {
    callsScanned: number;
    callsWithTones: number;
    callsWithCandidates?: number;
    discoverErrors?: number;
    patternsBelowThreshold?: number;
    partialPatterns?: ToneHistoryPartialPattern[];
    callsRequired: number;
    lookbackHours?: number;
    suggestions: ToneHistorySuggestion[];
    message?: string;
}

export interface UnitAliasSuggestion {
    candidateId: number;
    systemId: number;
    unitRef: number;
    suggestedLabel: string;
    reason?: string;
    usedOpenAI: boolean;
    sightings: number;
    sampleCallIds?: number[];
    sampleTranscript?: string;
    firstSeenAt: number;
    lastSeenAt: number;
    ready: boolean;
    talkgroupIds?: number[];
}

export interface UnitAliasLearnStatus {
    enabled: boolean;
    callsRequired: number;
    pendingReady: number;
    pendingAll: number;
}

export interface UnitAliasSuggestionsResponse {
    status: UnitAliasLearnStatus;
    suggestions: UnitAliasSuggestion[];
}

export interface UnitAliasScanResponse {
    callsScanned: number;
    callsWithUnits: number;
    candidatesTouched: number;
    readyCount: number;
    lookbackHours: number;
    callsRequired: number;
    suggestions: UnitAliasSuggestion[];
    message?: string;
}

export interface Site {
    id?: number | null;
    label?: string;
    order?: number;
    siteRef?: string;        // Site ID as string to preserve leading zeros (e.g., "001", "021")
    rfss?: number;           // Radio Frequency Sub-System ID
    frequencies?: number[];  // MHz frequencies for this site
}

export interface System {
    id?: number | null;
    systemId?: number;      // Database primary key
    systemRef?: number;     // Radio reference ID
    alert?: string;
    autoPopulate?: boolean;
    blacklists?: string;
    delay?: number;
    label?: string;
    led?: string | null;
    order?: number | null;
    sites?: Site[];
    talkgroups?: Talkgroup[];
    type?: string;
    units?: Unit[];
    noAudioAlertsEnabled?: boolean;     // Enable no-audio alerts for this system
    noAudioThresholdMinutes?: number;   // Minutes without audio before alerting
    retentionDays?: number;             // Days to retain calls; 0 = use global pruneDays
    duplicateDetectionEnabled?: boolean; // Per-system duplicate suppression when global is on
    alertsEnabled?: boolean;            // Admin toggle: false disables all alerts & transcription for this system
    /** When true (default), auto-populated talkgroups are created with alerts enabled */
    autoPopulateAlertsEnabled?: boolean;
    /** When true, merge heard unit ID + label from calls into this system's unit list (default off; independent of autoPopulate) */
    autoPopulateUnits?: boolean;
    transcriptionPrompt?: string;       // Custom Whisper/AssemblyAI prompt; overrides global when non-empty
    autoLearnToneSets?: boolean;
    autoLearnToneSetsTagIds?: number[];
    autoLearnToneSetsAutoOffDays?: number;
    autoLearnToneSetsExpiresAt?: number;
    bulkToneDetectionEnabled?: boolean;
    bulkToneDetectionTagIds?: number[];
    bulkToneDetectionAutoOffDays?: number;
    bulkToneDetectionExpiresAt?: number;
    autoLearnUnitAliases?: boolean;
    autoLearnUnitAliasesTagIds?: number[];
    autoLearnUnitAliasesAutoOffDays?: number;
    autoLearnUnitAliasesExpiresAt?: number;
    incidentMapping?: IncidentMappingConfig;
    /** Takes uploads and hands each call to the subsystem that owns its talkgroup; hidden from listeners. */
    isMain?: boolean;
    /** Database ids of the main systems this subsystem is under. */
    parentIds?: number[];
    /** Talkgroup ID → main system database id, for subsystems under more than one main system. */
    talkgroupNetworks?: Record<string, number>;
    radioReference?: RadioReferenceLink;
}

export interface RadioReferenceLink {
    systemId: number;
    systemName: string;
    stateId: number;
    stateName: string;
    countyId: number;
    countyName: string;
}

export interface RRFields {
    label: string;
    name: string;
    group: string;
    tag: string;
}

export interface RRReviewItem {
    systemId: number;
    systemLabel: string;
    ref: number;
    category: string;
    current: RRFields;
    proposed: RRFields;
    changes: string[];
    reasons?: string[];
}

export interface RRReview {
    systemId: number;
    systemLabel: string;
    rrSystemId: number;
    rrSystemName: string;
    checkedAt: number;
    error?: string;
    talkgroups: number;
    rrTalkgroups: number;
    fill: RRReviewItem[];
    differ: RRReviewItem[];
    missing: RRReviewItem[];
    notInRR: RRReviewItem[];
    targets: { id: number; label: string }[];
    groupMap: Record<string, string>;
}

export interface RRUpdateSummary {
    systemId: number;
    systemLabel: string;
    isMain: boolean;
    rrSystemId: number;
    rrSystemName: string;
    checkedAt: number;
    running: boolean;
    error?: string;
    fill: number;
    differ: number;
    missing: number;
    notInRR: number;
}

export interface Tag {
    id?: number;
    alert?: string;
    label?: string;
    led?: string;
    order?: number;
    color?: string;
}

export interface Talkgroup {
    id?: number | null;
    talkgroupId?: number;    // Database primary key
    talkgroupRef?: number;   // Radio reference ID
    alert?: string;
    delay?: number;
    frequency?: number | null;
    groupIds?: number[];
    label?: string;
    led?: string | null;
    name?: string;
    order?: number;
    tagId?: number;
    type?: string;
    toneDetectionEnabled?: boolean;
    toneSets?: any[];
    // Per-channel ThinLine 911 forwarding
    toneDownstreamEnabled?: boolean;
    toneDownstreamURL?: string;
    toneDownstreamAPIKey?: string;
    // Alert cooldown: suppress repeat notifications for N seconds after an alert fires (0 = off)
    alertCooldownSeconds?: number;
    // Cross-talkgroup voice association (0 = disabled)
    linkedVoiceTalkgroupRef?: number;
    linkedVoiceWindowSeconds?: number;
    linkedVoiceMinDurationSeconds?: number;
    // Admin toggle: false disables all alerts & transcription for this talkgroup
    alertsEnabled?: boolean;
    // Custom transcription prompt; overrides system and global prompts when non-empty
    transcriptionPrompt?: string;
    autoLearnToneSets?: boolean;
    autoLearnUnitAliases?: boolean;
    alertingTalkgroup?: boolean;
    /** Alerting TG: alert on every voiced call (default). Off = keyword alerts only. */
    alertEveryCall?: boolean;
    hidden?: boolean;                   // Hidden from user channel list and no new calls ingested; history kept
    /** Skip STT for this talkgroup (alert-driven or Transcribe all calls). */
    transcriptionExclude?: boolean;
    transcribeOnToneOnly?: boolean;
    /** Skip duplicate-call detection for this talkgroup (e.g. single-site conventional/simplex). */
    duplicateDetectionExclude?: boolean;
    retentionDays?: number;             // Days to retain calls; 0 = inherit system/global
    incidentMapping?: IncidentMappingConfig;
}

export interface Unit {
    id?: number | null;
    label?: string;
    order?: number;
    unitRef?: number;
    unitFrom?: number;
    unitTo?: number;
}

export interface ListenerDeviceSnapshot {
    ip: string;
    clientKind: 'web' | 'mobile' | string;
    livefeedActive: boolean;
    connectedAt: string;
    pinExpired: boolean;
}

export interface ListenerUserSnapshot {
    userId: number;
    email: string;
    firstName: string;
    lastName: string;
    anonymous?: boolean;
    deviceCount: number;
    devices: ListenerDeviceSnapshot[];
}

export interface ListenerVisit {
    id: number;
    userId?: number;
    ip: string;
    userAgent: string;
    origin: string;
    referer: string;
    acceptLanguage: string;
    clientKind: string;
    listenLink: string;
    how: string;
    authNote: string;
    detail: string;
    hits: number;
    badPins: number;
    openedAt: number;
    lastSeenAt: number;
    closedAt: number;
}

export interface ListenersSnapshot {
    totalConnections: number;
    uniqueUsers: number;
    anonymousConnections: number;
    listeners: ListenerUserSnapshot[];
    recentAnonymous?: ListenerVisit[];
}

enum url {
    alerts = 'alerts',
    alertRetentionDays = 'alert-retention-days',
    calls = 'calls',
    config = 'config',
    login = 'login',
    logout = 'logout',
    logs = 'logs',
    logsCategories = 'logs/categories',
    copilotChat = 'copilot/chat',
    copilotChatStream = 'copilot/chat/stream',
    options = 'options',
    password = 'password',
    purge = 'purge',
    systemhealth = 'systemhealth',
    listeners = 'listeners',
    systemNoAudioSettings = 'system-no-audio-settings',
    systemRetentionSettings = 'system-retention-settings',
    systemDuplicateDetectionSettings = 'system-duplicate-detection-settings',
    toneDetectionIssueThreshold = 'tone-detection-issue-threshold',
    noAudioThresholdMinutes = 'no-audio-threshold-minutes',
    noAudioMultiplier = 'no-audio-multiplier',
    systemHealthAlertsEnabled = 'system-health-alerts-enabled',
    systemHealthAlertSettings = 'system-health-alert-settings',
    sdrtrunkHealth = 'sdrtrunk-health',
    sdrtrunkCommand = 'sdrtrunk-command',
}

const SESSION_STORAGE_KEY = 'rdio-scanner-admin-token';
const LIMITED_TOKEN_PREFIX = 'tlr-role-';

/** Fixed relay server URL — must match server/getRelayServerURL() in TLR server. */
export const RELAY_SERVER_URL = 'https://app.thinlineradio.com';

declare global {
    interface Window {
        webkitAudioContext: typeof AudioContext;
    }
}

@Injectable()
export class RdioScannerAdminService implements OnDestroy {
    Alerts: Alerts | undefined;

    event = new EventEmitter<AdminEvent>();

    private audioContext: AudioContext | undefined;

    private configWebSocket: WebSocket | undefined;

    private _docker = false;
    private _passwordNeedChange = false;

    get authenticated() {
        return !!this.token;
    }

    /** Session opened through an admin role rather than as a system admin. */
    get limited(): boolean {
        return this.token.startsWith(LIMITED_TOKEN_PREFIX);
    }

    session: AdminSession | undefined;

    /** Whether the current session may use a permission. System admins may use all of them. */
    can(permission: string): boolean {
        if (!this.limited) return true;
        return !!this.session?.permissions?.includes(permission);
    }

    async loadSession(): Promise<AdminSession | undefined> {
        const token = this.token;
        if (!token) {
            this.session = undefined;
            return undefined;
        }
        try {
            const session = await firstValueFrom(this.ngHttpClient.get<AdminSession>(
                this.getUrl('session'),
                { headers: new HttpHeaders({ Authorization: token }), responseType: 'json' },
            ));
            if (this.token === token) {
                this.session = session;
                this.event.emit({ session });
            }
        } catch (error) {
            // A token replaced while this request was in flight must not log out its successor.
            if (this.token === token) {
                this.errorHandler(error);
            }
        }
        return this.session;
    }

    async getAdminRoles(): Promise<{ roles: AdminRole[]; permissions: AdminPermission[] }> {
        return firstValueFrom(this.ngHttpClient.get<{ roles: AdminRole[]; permissions: AdminPermission[] }>(
            this.getUrl('roles'),
            { headers: this.getHeaders(), responseType: 'json' },
        ));
    }

    async saveAdminRole(role: { id?: number; name: string; permissions: string[] }): Promise<AdminRole> {
        const options = { headers: this.getHeaders(), responseType: 'json' as const };
        return firstValueFrom(role.id
            ? this.ngHttpClient.put<AdminRole>(this.getUrl(`roles/${role.id}`), role, options)
            : this.ngHttpClient.post<AdminRole>(this.getUrl('roles'), role, options));
    }

    async deleteAdminRole(id: number): Promise<void> {
        await firstValueFrom(this.ngHttpClient.delete(this.getUrl(`roles/${id}`), { headers: this.getHeaders() }));
    }

    async getUserAdminRole(userId: number): Promise<{ roleId: number; systemAdmin: boolean }> {
        return firstValueFrom(this.ngHttpClient.get<{ roleId: number; systemAdmin: boolean }>(
            this.getUrl(`users/${userId}/admin-role`),
            { headers: this.getHeaders(), responseType: 'json' },
        ));
    }

    async setUserAdminRole(userId: number, roleId: number): Promise<void> {
        await firstValueFrom(this.ngHttpClient.put(
            this.getUrl(`users/${userId}/admin-role`),
            { roleId },
            { headers: this.getHeaders(), responseType: 'json' },
        ));
    }

    get docker() {
        return this._docker;
    }

    get passwordNeedChange() {
        return this._passwordNeedChange;
    }

    getToken(): string {
        return this.token;
    }

    /** Set a token issued externally (e.g. by Central Management for passwordless admin access). */
    setTokenFromExternal(token: string): void {
        this.token = token;
        this.loadSession();
        this.event.emit({ authenticated: this.authenticated });
    }

    private get token(): string {
        return window?.sessionStorage?.getItem(SESSION_STORAGE_KEY) || '';
    }

    private set token(token: string) {
        if (token) {
            window?.sessionStorage?.setItem(SESSION_STORAGE_KEY, token);
        } else {
            window?.sessionStorage?.removeItem(SESSION_STORAGE_KEY);
        }
    }

    constructor(
        appUpdateService: AppUpdateService,
        private matSnackBar: MatSnackBar,
        private ngFormBuilder: FormBuilder,
        private ngHttpClient: HttpClient,
    ) {
        this.configWebSocketOpen();
        if (this.token) {
            this.loadSession();
        }
    }

    ngOnDestroy(): void {
        this.event.complete();

        this.configWebSocketClose();
    }

    async changePassword(currentPassword: string, newPassword: string): Promise<void> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.post<{ passwordNeedChange: boolean }>(
                this.getUrl(url.password),
                { currentPassword, newPassword },
                { headers: this.getHeaders(), responseType: 'json' },
            ));

            this._passwordNeedChange = res.passwordNeedChange;

            this.event.next({ passwordNeedChange: this.passwordNeedChange });

        } catch (error) {
            this.errorHandler(error);

            throw error;

        }
    }

    // Deduplication: if a getConfig HTTP request is already in-flight, reuse the same promise
    // instead of firing a second parallel request that returns the same data.
    private _getConfigPromise: Promise<Config> | undefined;

    async getConfig(): Promise<Config> {
        if (this._getConfigPromise) {
            return this._getConfigPromise;
        }
        this._getConfigPromise = this._fetchConfig().finally(() => {
            this._getConfigPromise = undefined;
        });
        return this._getConfigPromise;
    }

    private async _fetchConfig(): Promise<Config> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.get<{
                config: Config;
                docker: boolean;
                passwordNeedChange: boolean;
            }>(
                this.getUrl(url.config),
                { headers: this.getHeaders(), responseType: 'json' },
            ));

            if (res.docker !== this._docker) {
                this._docker = res.docker;

                this.event.emit({ docker: this.docker })
            }

            if (res.passwordNeedChange !== this._passwordNeedChange) {
                this._passwordNeedChange = res.passwordNeedChange;

                this.event.emit({ passwordNeedChange: this.passwordNeedChange });
            }

            return res.config;

        } catch (error) {
            this.errorHandler(error);
        }

        return {};
    } // end _fetchConfig

    async getLogCategories(): Promise<LogCategory[]> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.get<{ categories: LogCategory[] }>(
                this.getUrl(url.logsCategories),
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return res?.categories ?? [];
        } catch (error) {
            this.errorHandler(error);
            return [];
        }
    }

    async getLogs(options: LogsQueryOptions): Promise<LogsQuery | undefined> {
        try {
            const payload: Record<string, unknown> = { ...options };
            if (payload['date'] instanceof Date) {
                payload['date'] = (payload['date'] as Date).toISOString();
            }
            if (Array.isArray(payload['categories']) && (payload['categories'] as string[]).length === 0) {
                delete payload['categories'];
            }
            if (payload['search'] === '') {
                delete payload['search'];
            }

            const res = await firstValueFrom(this.ngHttpClient.post<LogsQuery>(
                this.getUrl(url.logs),
                payload,
                { headers: this.getHeaders(), responseType: 'json' },
            ));

            return res;

        } catch (error) {
            this.errorHandler(error);

            return undefined;
        }
    }

    async getCalls(options: CallsQueryOptions): Promise<CallsQuery | undefined> {
        try {
            // Convert Date to ISO string if present
            const payload: any = { ...options };
            if (payload.date instanceof Date) {
                payload.date = payload.date.toISOString();
            }

            const res = await firstValueFrom(this.ngHttpClient.post<CallsQuery>(
                this.getUrl(url.calls),
                payload,
                { headers: this.getHeaders(), responseType: 'json' },
            ));

            // Convert dateTime strings to Date objects
            if (res && res.results) {
                res.results = res.results.map(result => ({
                    ...result,
                    dateTime: new Date(result.dateTime)
                }));
            }

            return res;

        } catch (error) {
            this.errorHandler(error);

            return undefined;
        }
    }

    async loadAlerts(): Promise<void> {
        // Alerts are hardcoded oscillator beep patterns that NEVER change at runtime.
        // In-memory cache: skip if already loaded this session.
        if (this.Alerts) {
            return;
        }
        // Persistent cache: they're baked into the server binary so the data
        // is identical on every fetch. Serve from localStorage to avoid the
        // HTTP round-trip entirely on subsequent page loads.
        const ALERTS_CACHE_KEY = 'rdio-scanner-admin-alerts-cache';
        try {
            const cached = localStorage.getItem(ALERTS_CACHE_KEY);
            if (cached) {
                this.Alerts = JSON.parse(cached);
                return;
            }
        } catch (_) { /* ignore localStorage errors */ }

        try {
            this.Alerts = await firstValueFrom(this.ngHttpClient.get<Alerts>(
                this.getUrl(url.alerts),
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            // Persist for future page loads
            try { localStorage.setItem(ALERTS_CACHE_KEY, JSON.stringify(this.Alerts)); } catch (_) { /* ignore */ }
        } catch (error) {
            this.errorHandler(error);
        }
    }

    async sendSdrtrunkCommand(body: { apiKeyId: number; command: string; name?: string; enabled?: boolean }): Promise<{ ok: boolean; error?: string }> {
        try {
            return await firstValueFrom(this.ngHttpClient.post<{ ok: boolean; error?: string }>(
                this.getUrl(url.sdrtrunkCommand),
                body,
                { headers: this.getHeaders(), responseType: 'json' },
            ));
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    async getSdrtrunkHealth(): Promise<{ sources: any[]; offlineRepeatMinutes: number }> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.get<{ sources: any[]; offlineRepeatMinutes: number }>(
                this.getUrl(url.sdrtrunkHealth),
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return res;
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    // muteMinutes: > 0 mutes a site's alerts for that long, 0 turns them on, -1 turns them off.
    // offlineRepeatMinutes: how often a site-down alert repeats; 0 alerts once.
    async saveSdrtrunkHealthAlerts(body: { apiKeyId?: number; muteMinutes?: number; offlineRepeatMinutes?: number; notControlChannel?: { label: string; enabled: boolean } }): Promise<{ sources: any[]; offlineRepeatMinutes: number }> {
        try {
            return await firstValueFrom(this.ngHttpClient.post<{ sources: any[]; offlineRepeatMinutes: number }>(
                this.getUrl(url.sdrtrunkHealth),
                body,
                { headers: this.getHeaders(), responseType: 'json' },
            ));
        } catch (error: any) {
            if (error?.error?.error) {
                throw new Error(error.error.error);
            }
            this.errorHandler(error);
            throw error;
        }
    }

    async getSystemHealth(limit: number = 100, includeDismissed: boolean = false): Promise<{ alerts: any[], count: number }> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.get<{ alerts: any[], count: number }>(
                `${this.getUrl(url.systemhealth)}&limit=${limit}&includeDismissed=${includeDismissed}`,
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return res;
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    async getListeners(): Promise<ListenersSnapshot> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.get<ListenersSnapshot>(
                this.getUrl(url.listeners),
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return res;
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    async getUserPresence(userId: number): Promise<ListenerVisit[]> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.get<{ visits: ListenerVisit[] }>(
                this.getUrl(`/users/${userId}/presence`),
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return res?.visits || [];
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    async dismissSystemAlert(alertId: number): Promise<void> {
        try {
            // Use admin endpoint for dismissing alerts (uses admin token authentication)
            // Backend expects PUT to /admin/systemhealth with alertId in body
            await firstValueFrom(this.ngHttpClient.put(
                this.getUrl(url.systemhealth),
                { alertId },
                { headers: this.getHeaders(), responseType: 'json' },
            ));
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    async copilotChat(messages: CopilotMessage[]): Promise<CopilotChatResponse> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.post<CopilotChatResponse>(
                this.getUrl(url.copilotChat),
                { messages: messages.map(m => ({ role: m.role, content: m.content })) },
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return res;
        } catch (error) {
            this.errorHandler(error);
            if (error instanceof HttpErrorResponse) {
                const body = error.error;
                const msg = typeof body === 'object' && body?.error
                    ? String(body.error)
                    : error.message;
                throw new Error(msg);
            }
            throw error;
        }
    }

    /**
     * Stream one assistant turn via NDJSON. Calls onEvent for each line; resolves on done.
     */
    async copilotChatStream(
        request: CopilotTurnRequest,
        onEvent: (ev: CopilotStreamEvent) => void,
        signal?: AbortSignal,
    ): Promise<CopilotChatResponse> {
        const headers = {
            ...this.getFetchHeaders(),
            'Content-Type': 'application/json',
            Accept: 'application/x-ndjson',
        };

        let response: Response;
        try {
            response = await fetch(this.getUrl(url.copilotChatStream), {
                method: 'POST',
                headers,
                body: JSON.stringify(request),
                signal,
            });
        } catch (error) {
            if (signal?.aborted) {
                throw new Error('Cancelled');
            }
            throw error instanceof Error ? error : new Error('Assistant request failed');
        }

        if (!response.ok) {
            let msg = `Assistant request failed (${response.status})`;
            try {
                const errBody = await response.json();
                if (errBody?.error) {
                    msg = String(errBody.error);
                }
            } catch { /* ignore */ }
            throw new Error(msg);
        }

        const reader = response.body?.getReader();
        if (!reader) {
            throw new Error('Streaming unsupported by browser');
        }

        const decoder = new TextDecoder();
        let buffer = '';

        const handle = (line: string): CopilotChatResponse | undefined => {
            const trimmed = line.trim();
            if (!trimmed) {
                return undefined;
            }
            let ev: CopilotStreamEvent;
            try {
                ev = JSON.parse(trimmed) as CopilotStreamEvent;
            } catch {
                return undefined;
            }
            if (ev.type === 'error') {
                throw new Error(ev.error || 'Assistant stream error');
            }
            onEvent(ev);
            if (ev.type === 'done') {
                return {
                    message: { role: 'assistant', content: ev.content || '' },
                    toolsUsed: ev.toolsUsed,
                    pending: ev.pending,
                    transcript: ev.transcript,
                };
            }
            return undefined;
        };

        while (true) {
            const { done, value } = await reader.read();
            if (done) {
                break;
            }
            buffer += decoder.decode(value, { stream: true });
            const lines = buffer.split('\n');
            buffer = lines.pop() ?? '';
            for (const line of lines) {
                const res = handle(line);
                if (res) {
                    return res;
                }
            }
        }
        const res = handle(buffer);
        if (res) {
            return res;
        }
        throw new Error(signal?.aborted ? 'Cancelled' : 'Assistant stream ended without a response');
    }

    async getTranscriptionFailures(): Promise<{ calls: any[], count: number }> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.get<{ calls: any[], count: number }>(
                this.getUrl('transcription-failures'),
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return res;
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    async resetTranscriptionFailures(callIds?: number[]): Promise<void> {
        try {
            await firstValueFrom(this.ngHttpClient.post(
                this.getUrl('transcription-failures'),
                { callIds: callIds || [] },
                { headers: this.getHeaders(), responseType: 'json' },
            ));
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    async getTranscriptionFailureThreshold(): Promise<number> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.get<{ threshold: number }>(
                this.getUrl('transcription-failure-threshold'),
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return res.threshold || 10;
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    async setTranscriptionFailureThreshold(threshold: number): Promise<void> {
        try {
            await firstValueFrom(this.ngHttpClient.post(
                this.getUrl('transcription-failure-threshold'),
                { threshold },
                { headers: this.getHeaders(), responseType: 'json' },
            ));
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    async getAlertRetentionDays(): Promise<number> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.get<{ retentionDays: number }>(
                this.getUrl(url.alertRetentionDays),
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return res.retentionDays || 5;
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    async setAlertRetentionDays(retentionDays: number): Promise<void> {
        try {
            await firstValueFrom(this.ngHttpClient.post(
                this.getUrl(url.alertRetentionDays),
                { retentionDays },
                { headers: this.getHeaders(), responseType: 'json' },
            ));
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    async getToneDetectionIssueThreshold(): Promise<number> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.get<{ threshold: number }>(
                this.getUrl(url.toneDetectionIssueThreshold),
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return res.threshold || 5;
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    async setToneDetectionIssueThreshold(threshold: number): Promise<void> {
        try {
            await firstValueFrom(this.ngHttpClient.post(
                this.getUrl(url.toneDetectionIssueThreshold),
                { threshold },
                { headers: this.getHeaders(), responseType: 'json' },
            ));
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    async getNoAudioThresholdMinutes(): Promise<number> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.get<{ threshold: number }>(
                this.getUrl(url.noAudioThresholdMinutes),
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return res.threshold || 30;
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    async setNoAudioThresholdMinutes(threshold: number): Promise<void> {
        try {
            await firstValueFrom(this.ngHttpClient.post(
                this.getUrl(url.noAudioThresholdMinutes),
                { threshold },
                { headers: this.getHeaders(), responseType: 'json' },
            ));
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    async getNoAudioMultiplier(): Promise<number> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.get<{ multiplier: number }>(
                this.getUrl(url.noAudioMultiplier),
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return res.multiplier || 1.5;
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    async setNoAudioMultiplier(multiplier: number): Promise<void> {
        try {
            await firstValueFrom(this.ngHttpClient.post(
                this.getUrl(url.noAudioMultiplier),
                { multiplier },
                { headers: this.getHeaders(), responseType: 'json' },
            ));
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    async getSystemHealthAlertsEnabled(): Promise<boolean> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.get<{ enabled: boolean }>(
                this.getUrl(url.systemHealthAlertsEnabled),
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return res.enabled !== false; // Default to true if not set
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    async setSystemHealthAlertsEnabled(enabled: boolean): Promise<void> {
        try {
            await firstValueFrom(this.ngHttpClient.post(
                this.getUrl(url.systemHealthAlertsEnabled),
                { enabled },
                { headers: this.getHeaders(), responseType: 'json' },
            ));
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    async getSystemHealthAlertSettings(): Promise<any> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.get<any>(
                this.getUrl(url.systemHealthAlertSettings),
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return res;
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    async updateSystemHealthAlertSettings(settings: any): Promise<void> {
        try {
            await firstValueFrom(this.ngHttpClient.post(
                this.getUrl(url.systemHealthAlertSettings),
                settings,
                { headers: this.getHeaders(), responseType: 'json' },
            ));
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    getCallAudioUrl(callId: number): string {
        return this.getUrl(`call-audio/${callId}`);
    }

    /** Exchange a TLR user PIN for an admin JWT (system admin SSO). */
    async ssoLogin(pin: string): Promise<boolean> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.post<{ token: string }>(
                '/api/admin/sso',
                { pin },
                { responseType: 'json' },
            ));
            if (!res?.token) return false;
            this.token = res.token;
            await this.loadSession();
            this.event.emit({ authenticated: true, passwordNeedChange: false });
            this.configWebSocketOpen();
            return true;
        } catch {
            return false;
        }
    }

    /** Fetch whether password-based admin login is disabled (public, no auth required). */
    async getLoginConfig(): Promise<{ adminPasswordLoginDisabled: boolean; version?: string }> {
        try {
            return await firstValueFrom(this.ngHttpClient.get<{ adminPasswordLoginDisabled: boolean; version?: string }>(
                '/api/admin/login-config',
                { responseType: 'json' },
            ));
        } catch {
            return { adminPasswordLoginDisabled: false };
        }
    }

    async login(password: string): Promise<boolean> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.post<{
                passwordNeedChange: boolean,
                token: string
            }>(
                this.getUrl(url.login),
                { password },
                { headers: this.getHeaders(), responseType: 'json' },
            ));

            this.token = res.token;

            this._passwordNeedChange = res.passwordNeedChange;

            this.event.emit({
                authenticated: this.authenticated,
                passwordNeedChange: res.passwordNeedChange,
            });

            this.configWebSocketOpen();

            return !!this.token;

        } catch (error: any) {
            // Check if IP is blocked due to too many failed attempts
            // Must check BEFORE calling errorHandler to avoid processing the error object
            if (error?.error?.blocked && error?.error?.retryAfter) {
                // Reload page with query params to show countdown
                const currentUrl = window.location.pathname;
                window.location.href = `${currentUrl}?seconds=${error.error.retryAfter}`;
                return false;
            }
            
            this.errorHandler(error);

            return false;
        }
    }

    async logout(): Promise<boolean> {
        try {
            await this.ngHttpClient.post(
                this.getUrl(url.logout),
                null,
                { headers: this.getHeaders(), responseType: 'text' },
            ).toPromise();

            this.configWebSocketClose();

            this.token = '';
            this.session = undefined;

            this.event.emit({ authenticated: this.authenticated });

            return true;

        } catch (error) {
            this.errorHandler(error);

            return false;
        }
    }

    async playAlert(name: string): Promise<void> {
        return new Promise((resolve) => {
            if (this.audioContext === undefined) {
                this.audioContext = new (window.AudioContext || window.webkitAudioContext)({ latencyHint: 'playback' });
            }

            if (this.Alerts !== undefined && name in this.Alerts) {
                const ctx = this.audioContext;

                const seq = this.Alerts[name];

                const gn = ctx.createGain();

                gn.gain.value = .1;

                gn.connect(ctx.destination);

                seq.forEach((beep, index) => {
                    const osc = ctx.createOscillator();

                    osc.connect(gn);

                    osc.frequency.value = beep.frequency;

                    osc.type = beep.type;

                    if (index === seq.length - 1) {
                        osc.onended = () => resolve();
                    }

                    osc.start(ctx.currentTime + beep.begin);

                    osc.stop(ctx.currentTime + beep.end);
                });

            } else {
                resolve();
            }
        });
    }

    async saveConfig(config: Config, isFullImport: boolean = false): Promise<SaveConfigResult> {
        try {
            let headers = this.getHeaders();
            if (isFullImport) {
                headers = headers.set('X-Full-Import', 'true');
            }
            
            const res = await firstValueFrom(this.ngHttpClient.put<{
                config: Config;
                importSummary?: ConfigImportSummaryItem[];
                importSummaryMessage?: string;
            }>(
                this.getUrl(url.config),
                config,
                { headers: headers, responseType: 'json' },
            ));

            return {
                config: res.config,
                importSummary: res.importSummary,
                importSummaryMessage: res.importSummaryMessage,
            };

        } catch (error) {
            this.errorHandler(error);

            throw error;
        }
    }

    /**
     * API-driven option save. Sends only the provided keys to PATCH /api/admin/options;
     * the server merges them over current options, persists, and broadcasts the new
     * config to live clients. Returns the updated full config on success.
     */
    async updateOptions(partial: { [key: string]: any }): Promise<Config | undefined> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.patch<{ config: Config }>(
                this.getUrl(url.options),
                partial,
                { headers: this.getHeaders(), responseType: 'json' },
            ));

            return res.config;

        } catch (error) {
            this.errorHandler(error);

            return undefined;
        }
    }

    /** List directories on the ThinLine Radio server filesystem (not the admin browser's machine). */
    async browseServerFs(path: string = ''): Promise<FsBrowseResponse> {
        try {
            // getUrl() already appends ?_t=… — use & for additional query params.
            const base = this.getUrl('fs/browse');
            const url = path
                ? `${base}&path=${encodeURIComponent(path)}`
                : base;
            return await firstValueFrom(this.ngHttpClient.get<FsBrowseResponse>(
                url,
                { headers: this.getHeaders(), responseType: 'json' },
            ));
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    /** API-driven save for the API Keys list. Sends the full list; server diffs + persists + emits. */
    async getApikeys(): Promise<any[]> {
        if (this.limited) {
            return [];
        }
        try {
            const res = await firstValueFrom(this.ngHttpClient.get<{ apikeys: any[] }>(
                this.getUrl('apikeys'),
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return res.apikeys || [];
        } catch (error) {
            this.errorHandler(error);
            return [];
        }
    }

    async saveApikeys(apikeys: any[]): Promise<any[] | undefined> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.put<{ apikeys: any[] }>(
                this.getUrl('apikeys'),
                apikeys,
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return res.apikeys;
        } catch (error) {
            this.errorHandler(error);
            return undefined;
        }
    }

    /** API-driven save for the Tags list. */
    async saveTags(tags: any[]): Promise<any[] | undefined> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.put<{ tags: any[] }>(
                this.getUrl('tags'), tags,
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return res.tags;
        } catch (error) {
            this.errorHandler(error);
            return undefined;
        }
    }

    /** API-driven save for the (talkgroup) Groups list. */
    async saveGroups(groups: any[]): Promise<any[] | undefined> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.put<{ groups: any[] }>(
                this.getUrl('talkgroup-groups'), groups,
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return res.groups;
        } catch (error) {
            this.errorHandler(error);
            return undefined;
        }
    }

    /** API-driven save for the Downstreams list. */
    async saveDownstreams(downstreams: any[]): Promise<any[] | undefined> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.put<{ downstreams: any[] }>(
                this.getUrl('downstreams'), downstreams,
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return res.downstreams;
        } catch (error) {
            this.errorHandler(error);
            return undefined;
        }
    }

    async getKeywordLists(): Promise<KeywordList[] | undefined> {
        try {
            return await firstValueFrom(this.ngHttpClient.get<KeywordList[]>(
                '/api/keyword-lists',
                { headers: this.getHeaders(), responseType: 'json' },
            ));
        } catch (error) {
            this.errorHandler(error);
            return undefined;
        }
    }

    async createKeywordList(list: Partial<KeywordList>): Promise<boolean> {
        try {
            await firstValueFrom(this.ngHttpClient.post(
                '/api/keyword-lists',
                list,
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return true;
        } catch (error) {
            this.errorHandler(error);
            return false;
        }
    }

    async updateKeywordList(listId: number, list: Partial<KeywordList>): Promise<boolean> {
        try {
            await firstValueFrom(this.ngHttpClient.put(
                `/api/keyword-lists/${listId}`,
                list,
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return true;
        } catch (error) {
            this.errorHandler(error);
            return false;
        }
    }

    async deleteKeywordList(listId: number): Promise<boolean> {
        try {
            await firstValueFrom(this.ngHttpClient.delete(
                `/api/keyword-lists/${listId}`,
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return true;
        } catch (error) {
            this.errorHandler(error);
            return false;
        }
    }

    async getCallNatures(): Promise<CallNature[] | undefined> {
        try {
            return await firstValueFrom(this.ngHttpClient.get<CallNature[]>(
                '/api/call-natures',
                { headers: this.getHeaders(), responseType: 'json' },
            ));
        } catch (error) {
            this.errorHandler(error);
            return undefined;
        }
    }

    async createCallNature(nature: Partial<CallNature>): Promise<boolean> {
        try {
            await firstValueFrom(this.ngHttpClient.post(
                '/api/call-natures',
                nature,
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return true;
        } catch (error) {
            this.errorHandler(error);
            return false;
        }
    }

    async updateCallNature(natureId: number, nature: Partial<CallNature>): Promise<boolean> {
        try {
            await firstValueFrom(this.ngHttpClient.put(
                `/api/call-natures/${natureId}`,
                nature,
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return true;
        } catch (error) {
            this.errorHandler(error);
            return false;
        }
    }

    async syncCallNatureCatalog(): Promise<CallNatureCatalogSync | undefined> {
        try {
            return await firstValueFrom(this.ngHttpClient.post<CallNatureCatalogSync>(
                '/api/call-natures/sync',
                {},
                { headers: this.getHeaders(), responseType: 'json' },
            ));
        } catch (error) {
            this.reportCallNatureError(error);
            return undefined;
        }
    }

    async clearCallNatures(): Promise<boolean> {
        try {
            await firstValueFrom(this.ngHttpClient.post(
                '/api/call-natures/clear',
                {},
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return true;
        } catch (error) {
            this.reportCallNatureError(error);
            return false;
        }
    }

    private reportCallNatureError(error: unknown): void {
        if (error instanceof HttpErrorResponse && error.status === 401) {
            this.errorHandler(error);
            return;
        }
        const body = error instanceof HttpErrorResponse && typeof error.error === 'string'
            ? error.error.trim()
            : '';
        this.matSnackBar.open(body || 'Call classification request failed', '', { duration: 5000 });
    }

    async deleteCallNature(natureId: number): Promise<boolean> {
        try {
            await firstValueFrom(this.ngHttpClient.delete(
                `/api/call-natures/${natureId}`,
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return true;
        } catch (error) {
            this.errorHandler(error);
            return false;
        }
    }

    async getCallNaturePhraseSuggestions(): Promise<CallNaturePhraseSuggestionsResponse | undefined> {
        try {
            return await firstValueFrom(this.ngHttpClient.get<CallNaturePhraseSuggestionsResponse>(
                '/api/call-nature-phrase-suggestions',
                { headers: this.getHeaders(), responseType: 'json' },
            ));
        } catch (error) {
            this.errorHandler(error);
            return undefined;
        }
    }

    async acceptCallNaturePhraseSuggestion(candidateId: number): Promise<boolean> {
        try {
            await firstValueFrom(this.ngHttpClient.post(
                `/api/call-nature-phrase-suggestions/${candidateId}/accept`,
                {},
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return true;
        } catch (error) {
            this.errorHandler(error);
            return false;
        }
    }

    async dismissCallNaturePhraseSuggestion(candidateId: number): Promise<boolean> {
        try {
            await firstValueFrom(this.ngHttpClient.post(
                `/api/call-nature-phrase-suggestions/${candidateId}/dismiss`,
                {},
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return true;
        } catch (error) {
            this.errorHandler(error);
            return false;
        }
    }

    async scanCallNaturePhrases(hours = 168, limit = 200): Promise<CallNaturePhraseScanResponse | undefined> {
        try {
            return await firstValueFrom(this.ngHttpClient.post<CallNaturePhraseScanResponse>(
                '/api/call-nature-phrase-scan',
                { hours, limit },
                { headers: this.getHeaders(), responseType: 'json' },
            ));
        } catch (error) {
            this.errorHandler(error);
            return undefined;
        }
    }

    /** API-driven save for the Dirwatch list. */
    async saveDirwatch(dirwatch: any[]): Promise<any[] | undefined> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.put<{ dirwatch: any[] }>(
                this.getUrl('dirwatch'), dirwatch,
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return res.dirwatch;
        } catch (error) {
            this.errorHandler(error);
            return undefined;
        }
    }

    /**
     * API-driven save for a SINGLE system. The server merges this one system into
     * the in-memory list, leaving every other system's talkgroups untouched (which
     * is essential because the UI lazy-loads talkgroups per system). Returns the
     * full, freshly-read systems list so the caller can pick up server-assigned ids.
     */
    /** Persist system list order only (admin Systems drag-reorder). */
    async saveSystemsOrder(orders: { id: number; order: number }[]): Promise<any[] | undefined> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.put<{ systems: any[] }>(
                this.getUrl('systems/order'), orders,
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return res.systems;
        } catch (error) {
            this.errorHandler(error);
            return undefined;
        }
    }

    async saveSystem(system: any): Promise<SaveSystemResult | undefined> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.put<{ systems: any[]; accessWarnings?: string[]; pendingTalkgroupRemovals?: number }>(
                this.getUrl('systems/save'), system,
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return { systems: res.systems, accessWarnings: res.accessWarnings || [], pendingTalkgroupRemovals: res.pendingTalkgroupRemovals || 0 };
        } catch (error) {
            if (error instanceof HttpErrorResponse && error.status === 400 && error.error?.error) {
                return { systems: [], accessWarnings: [], error: error.error.error };
            }
            if (error instanceof HttpErrorResponse && error.status === 409 && error.error?.removeTalkgroups) {
                return { systems: [], accessWarnings: [], error: error.error.error, removeTalkgroups: error.error.removeTalkgroups };
            }
            this.errorHandler(error);
            return undefined;
        }
    }

    async getRRUpdates(): Promise<RRUpdateSummary[]> {
        const res = await firstValueFrom(this.ngHttpClient.get<{ systems: RRUpdateSummary[] }>(
            this.getUrl('rr-updates'), { headers: this.getHeaders(), responseType: 'json' },
        ));
        return res.systems || [];
    }

    async getRRReview(systemId: number): Promise<{ review: RRReview | null; running: boolean }> {
        return firstValueFrom(this.ngHttpClient.get<{ review: RRReview | null; running: boolean }>(
            this.getUrl(`rr-updates/review?systemId=${systemId}`), { headers: this.getHeaders(), responseType: 'json' },
        ));
    }

    async checkRRUpdates(systemId: number): Promise<void> {
        await firstValueFrom(this.ngHttpClient.post(
            this.getUrl('rr-updates/check'), { systemId }, { headers: this.getHeaders(), responseType: 'json' },
        ));
    }

    async applyRRUpdates(body: {
        systemId: number;
        fill: { systemId: number; ref: number }[];
        differ: { systemId: number; ref: number }[];
        missing: { systemId: number; ref: number }[];
        fields?: string[];
    }): Promise<{ review: RRReview | null; applied: number; systems: any[] }> {
        return firstValueFrom(this.ngHttpClient.post<{ review: RRReview | null; applied: number; systems: any[] }>(
            this.getUrl('rr-updates/apply'), body, { headers: this.getHeaders(), responseType: 'json' },
        ));
    }

    /** API-driven delete for a SINGLE system by id. Returns the updated systems list. */
    async deleteSystem(id: number): Promise<any[] | undefined> {
        try {
            const res = await firstValueFrom(this.ngHttpClient.delete<{ systems: any[] }>(
                this.getUrl(`systems/delete/${id}`),
                { headers: this.getHeaders(), responseType: 'json' },
            ));
            return res.systems;
        } catch (error) {
            this.errorHandler(error);
            return undefined;
        }
    }

    async saveSystemNoAudioSettings(systemId: number, noAudioAlertsEnabled: boolean, noAudioThresholdMinutes: number): Promise<void> {
        try {
            await firstValueFrom(this.ngHttpClient.post(
                this.getUrl(url.systemNoAudioSettings),
                { 
                    systemId,
                    noAudioAlertsEnabled,
                    noAudioThresholdMinutes
                },
                { headers: this.getHeaders(), responseType: 'json' },
            ));
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    async saveSystemRetentionSettings(systemId: number, retentionDays: number): Promise<void> {
        try {
            await firstValueFrom(this.ngHttpClient.post(
                this.getUrl(url.systemRetentionSettings),
                {
                    systemId,
                    retentionDays,
                },
                { headers: this.getHeaders(), responseType: 'json' },
            ));
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    async saveSystemDuplicateDetectionSettings(systemId: number, duplicateDetectionEnabled: boolean): Promise<void> {
        try {
            await firstValueFrom(this.ngHttpClient.post(
                this.getUrl(url.systemDuplicateDetectionSettings),
                {
                    systemId,
                    duplicateDetectionEnabled,
                },
                { headers: this.getHeaders(), responseType: 'json' },
            ));
        } catch (error) {
            this.errorHandler(error);
            throw error;
        }
    }

    newApikeyForm(apikey?: Apikey): FormGroup {
        return this.ngFormBuilder.group({
            id: this.ngFormBuilder.control(apikey?.id),
            disabled: this.ngFormBuilder.control(apikey?.disabled),
            ident: this.ngFormBuilder.control(apikey?.ident, Validators.required),
            key: this.ngFormBuilder.control(apikey?.key, [Validators.required, this.validateApikey()]),
            order: this.ngFormBuilder.control(apikey?.order),
            lastCallAt: this.ngFormBuilder.control(apikey?.lastCallAt ?? 0),
            noAudioAlertsEnabled: this.ngFormBuilder.control(apikey?.noAudioAlertsEnabled ?? false),
            noAudioThresholdMinutes: this.ngFormBuilder.control(apikey?.noAudioThresholdMinutes ?? 10, [Validators.min(1)]),
            purpose: this.ngFormBuilder.control(apikey?.purpose === 'site' ? 'site' : 'upload'),
            systems: this.ngFormBuilder.control(apikey?.systems, Validators.required),
        });
    }

    newConfigForm(config?: Config): FormGroup {
        return this.ngFormBuilder.group({
            apikeys: this.ngFormBuilder.array(config?.apikeys?.map((apikey) => this.newApikeyForm(apikey)) || []),
            dirwatch: this.ngFormBuilder.array(config?.dirwatch?.map((dirwatch) => this.newDirwatchForm(dirwatch)) || []),
            downstreams: this.ngFormBuilder.array(config?.downstreams?.map((downstream) => this.newDownstreamForm(downstream)) || []),
            groups: this.ngFormBuilder.array(config?.groups?.map((group) => this.newGroupForm(group)) || []),
            options: this.newOptionsForm(config?.options),
            systems: this.ngFormBuilder.array(config?.systems?.map((system) => this.newSystemForm(system, true, true)) || []),
            tags: this.ngFormBuilder.array(config?.tags?.map((tag) => this.newTagForm(tag)) || []),
            users: this.ngFormBuilder.array(config?.users?.map((user) => this.newUserForm(user)) || []),
            userGroups: this.ngFormBuilder.array(config?.userGroups?.map((userGroup) => this.newUserGroupForm(userGroup)) || []),
            keywordLists: this.ngFormBuilder.array(config?.keywordLists?.map((list) => this.newKeywordListForm(list)) || []),
            version: this.ngFormBuilder.control(config?.version),
        });
    }

    newDirwatchForm(dirwatch?: Dirwatch): FormGroup {
        return this.ngFormBuilder.group({
            id: this.ngFormBuilder.control(dirwatch?.id),
            delay: this.ngFormBuilder.control(typeof dirwatch?.delay === 'number' ? Math.max(2000, dirwatch?.delay) : 2000),
            deleteAfter: this.ngFormBuilder.control(dirwatch?.deleteAfter),
            directory: this.ngFormBuilder.control(dirwatch?.directory, [Validators.required, this.validateDirectory()]),
            disabled: this.ngFormBuilder.control(dirwatch?.disabled),
            extension: this.ngFormBuilder.control(dirwatch?.extension, this.validateExtension()),
            frequency: this.ngFormBuilder.control(dirwatch?.frequency, Validators.min(1)),
            mask: this.ngFormBuilder.control(dirwatch?.mask, this.validateMask()),
            order: this.ngFormBuilder.control(dirwatch?.order),
            siteId: this.ngFormBuilder.control(dirwatch?.siteId),
            systemId: this.ngFormBuilder.control(dirwatch?.systemId, this.validateDirwatchSystemId()),
            talkgroupId: this.ngFormBuilder.control(dirwatch?.talkgroupId, this.validateDirwatchTalkgroupId()),
            type: this.ngFormBuilder.control(dirwatch?.type ?? 'default'),
        });
    }

    newDownstreamForm(downstream?: Downstream): FormGroup {
        return this.ngFormBuilder.group({
            id: this.ngFormBuilder.control(downstream?.id),
            apikey: this.ngFormBuilder.control(downstream?.apikey, [Validators.required, this.validateApikey()]),
            disabled: this.ngFormBuilder.control(downstream?.disabled),
            name: this.ngFormBuilder.control(downstream?.name),
            order: this.ngFormBuilder.control(downstream?.order),
            systems: this.ngFormBuilder.control(downstream?.systems, Validators.required),
            url: this.ngFormBuilder.control(downstream?.url, [Validators.required, this.validateUrl(), this.validateDownstreamUrl()]),
        });
    }

    newGroupForm(group?: Group): FormGroup {
        return this.ngFormBuilder.group({
            id: this.ngFormBuilder.control(group?.id),
            alert: this.ngFormBuilder.control(group?.alert || ''),
            label: this.ngFormBuilder.control(group?.label, Validators.required),
            led: this.ngFormBuilder.control(group?.led || ''),
            order: this.ngFormBuilder.control(group?.order),
        });
    }

    newUserForm(user?: User): FormGroup {
        return this.ngFormBuilder.group({
            id: this.ngFormBuilder.control(user?.id),
            email: this.ngFormBuilder.control(user?.email, [Validators.required, Validators.email]),
            firstName: this.ngFormBuilder.control(user?.firstName || ''),
            lastName: this.ngFormBuilder.control(user?.lastName || ''),
            password: this.ngFormBuilder.control(user?.password || ''),
            pin: this.ngFormBuilder.control(user?.pin || ''),
            verified: this.ngFormBuilder.control(user?.verified),
            systemAdmin: this.ngFormBuilder.control(user?.systemAdmin),
            pushSystemNoAudioAlerts: this.ngFormBuilder.control(user?.pushSystemNoAudioAlerts),
            pushApiKeyNoAudioAlerts: this.ngFormBuilder.control(user?.pushApiKeyNoAudioAlerts),
            systemNoAudioAlertSystems: this.ngFormBuilder.control(user?.systemNoAudioAlertSystems || '[]'),
            apiKeyNoAudioAlertApiKeys: this.ngFormBuilder.control(user?.apiKeyNoAudioAlertApiKeys || '[]'),
            forcePasswordReset: this.ngFormBuilder.control(user?.forcePasswordReset),
            suspended: this.ngFormBuilder.control(user?.suspended || false),
            isGroupAdmin: this.ngFormBuilder.control(user?.isGroupAdmin),
            userGroupId: this.ngFormBuilder.control(user?.userGroupId),
            userGroupIds: this.ngFormBuilder.control(user?.userGroupIds || (user?.userGroupId ? [user.userGroupId] : [])),
            connectionLimit: this.ngFormBuilder.control(user?.connectionLimit),
            delay: this.ngFormBuilder.control(user?.delay),
            zipCode: this.ngFormBuilder.control(user?.zipCode || ''),
            accountExpiresAt: this.ngFormBuilder.control(user?.accountExpiresAt),
            pinExpiresAt: this.ngFormBuilder.control(user?.pinExpiresAt),
            lastLogin: this.ngFormBuilder.control(user?.lastLogin),
            createdAt: this.ngFormBuilder.control(user?.createdAt),
            stripeCustomerId: this.ngFormBuilder.control(user?.stripeCustomerId || ''),
            stripeSubscriptionId: this.ngFormBuilder.control(user?.stripeSubscriptionId || ''),
            subscriptionStatus: this.ngFormBuilder.control(user?.subscriptionStatus || ''),
            settings: this.ngFormBuilder.control(user?.settings),
            systems: this.ngFormBuilder.control(user?.systems),
            systemDelays: this.ngFormBuilder.control(user?.systemDelays),
            talkgroupDelays: this.ngFormBuilder.control(user?.talkgroupDelays),
        });
    }

    newUserGroupForm(userGroup?: UserGroup): FormGroup {
        return this.ngFormBuilder.group({
            id: this.ngFormBuilder.control(userGroup?.id),
            name: this.ngFormBuilder.control(userGroup?.name, Validators.required),
            description: this.ngFormBuilder.control(userGroup?.description || ''),
            connectionLimit: this.ngFormBuilder.control(userGroup?.connectionLimit),
            delay: this.ngFormBuilder.control(userGroup?.delay),
            maxUsers: this.ngFormBuilder.control(userGroup?.maxUsers),
            allowAddExistingUsers: this.ngFormBuilder.control(userGroup?.allowAddExistingUsers),
            autoEnableNewTalkgroups: this.ngFormBuilder.control(userGroup?.autoEnableNewTalkgroups ?? false),
            isPublicRegistration: this.ngFormBuilder.control(userGroup?.isPublicRegistration),
            isFreeGroup: this.ngFormBuilder.control(userGroup?.isFreeGroup ?? false),
            adFreeExcluded: this.ngFormBuilder.control(userGroup?.adFreeExcluded ?? false),
            replacedByPaid: this.ngFormBuilder.control(userGroup?.replacedByPaid ?? false),
            features: this.ngFormBuilder.group({
                liveFeed: this.ngFormBuilder.control(userGroup?.features?.liveFeed ?? true),
                replay: this.ngFormBuilder.control(userGroup?.features?.replay ?? true),
                channels: this.ngFormBuilder.control(userGroup?.features?.channels ?? true),
                alerts: this.ngFormBuilder.control(userGroup?.features?.alerts ?? true),
                transcripts: this.ngFormBuilder.control(userGroup?.features?.transcripts ?? true),
                stats: this.ngFormBuilder.control(userGroup?.features?.stats ?? true),
                map: this.ngFormBuilder.control(userGroup?.features?.map ?? true),
                settings: this.ngFormBuilder.control(userGroup?.features?.settings ?? true),
                alertsSideRail: this.ngFormBuilder.control(userGroup?.features?.alertsSideRail ?? true),
            }),
            billingEnabled: this.ngFormBuilder.control(userGroup?.billingEnabled),
            billingMode: this.ngFormBuilder.control(userGroup?.billingMode || ''),
            stripePriceId: this.ngFormBuilder.control(userGroup?.stripePriceId || ''),
            pricingOptions: this.ngFormBuilder.control(userGroup?.pricingOptions),
            collectSalesTax: this.ngFormBuilder.control(userGroup?.collectSalesTax || false),
            taxMode: this.ngFormBuilder.control(userGroup?.taxMode || 'none'),
            stripeTaxRateId: this.ngFormBuilder.control(userGroup?.stripeTaxRateId || ''),
            createdAt: this.ngFormBuilder.control(userGroup?.createdAt),
            systemAccess: this.ngFormBuilder.control(userGroup?.systemAccess),
            systemDelays: this.ngFormBuilder.control(userGroup?.systemDelays),
            talkgroupDelays: this.ngFormBuilder.control(userGroup?.talkgroupDelays),
        });
    }

    newKeywordListForm(list?: KeywordList): FormGroup {
        return this.ngFormBuilder.group({
            id: this.ngFormBuilder.control(list?.id),
            label: this.ngFormBuilder.control(list?.label || '', Validators.required),
            description: this.ngFormBuilder.control(list?.description || ''),
            keywords: this.ngFormBuilder.control(list?.keywords || []),
            order: this.ngFormBuilder.control(list?.order || 0),
            createdAt: this.ngFormBuilder.control(list?.createdAt),
        });
    }

    	newOptionsForm(options?: Options): FormGroup {
        // Build transcription config
        const transcriptionConfig = options?.transcriptionConfig || {
            enabled: false,
            provider: 'whisper-api',
            backupProvider: '',
            language: 'en',
            prompt: '',
            workerPoolSize: 1, // Default 1 for safety; users with adequate VRAM can increase
            minCallDuration: 0, // 0 = no minimum duration floor
            whisperAPIURL: 'http://localhost:8000',
            whisperAPIKey: '',
            whisperAPIModel: 'whisper-1',
            azureKey: '',
            azureRegion: 'eastus',
            googleAPIKey: '',
            googleCredentials: '',
            geminiAPIKey: '',
            geminiModel: 'gemini-3.1-flash-lite',
            assemblyAIKey: '',
            assemblyAISpeechModel: '',
            assemblyAIWordBoost: [],
            cloudflareAccountID: '',
            cloudflareAPIToken: '',
            cloudflareModel: '@cf/openai/whisper-large-v3-turbo',
        };
        
		return this.ngFormBuilder.group({
		audioConversion: this.ngFormBuilder.control(options?.audioConversion),
		autoPopulate: this.ngFormBuilder.control(options?.autoPopulate),
		branding: this.ngFormBuilder.control(options?.branding),
			uiAccentColor: this.ngFormBuilder.control(options?.uiAccentColor || '#ff5b2e'),
			defaultSystemDelay: this.ngFormBuilder.control(options?.defaultSystemDelay ?? 0, [Validators.required, Validators.min(0)]),
            disableDuplicateDetection: this.ngFormBuilder.control(options?.disableDuplicateDetection ?? false),
            duplicateDetectionTimeFrame: this.ngFormBuilder.control(
                normalizedDuplicateDetectionTimeFrameMs(options?.duplicateDetectionTimeFrame),
                [Validators.required, Validators.min(1000)],
            ),
            duplicateTimestampWindow: this.ngFormBuilder.control(
                normalizedDuplicateTimestampWindowMs(options?.duplicateTimestampWindow),
                [Validators.required, Validators.min(100), Validators.max(30000)],
            ),
            duplicateRadioTimestampWindow: this.ngFormBuilder.control(
                normalizedDuplicateRadioTimestampWindowMs(options?.duplicateRadioTimestampWindow),
                [Validators.required, Validators.min(0), Validators.max(30000)],
            ),
            audioFingerprintEnabled: this.ngFormBuilder.control(options?.audioFingerprintEnabled ?? false),
            audioFingerprintThreshold: this.ngFormBuilder.control(options?.audioFingerprintThreshold ?? 0.25, [Validators.required, Validators.min(0), Validators.max(1)]),
            audioFingerprintTimeFrame: this.ngFormBuilder.control(options?.audioFingerprintTimeFrame ?? 5000, [Validators.required, Validators.min(0)]),
            email: this.ngFormBuilder.control(options?.email),
            keypadBeeps: this.ngFormBuilder.control(options?.keypadBeeps || 'uniden', Validators.required),
            maxClients: this.ngFormBuilder.control(options?.maxClients ?? 100, [Validators.required, Validators.min(1)]),
            playbackGoesLive: this.ngFormBuilder.control(options?.playbackGoesLive ?? false),
            pruneDays: this.ngFormBuilder.control(options?.pruneDays ?? 0, [Validators.required, Validators.min(0)]),
            pruneTime: this.ngFormBuilder.control(options?.pruneTime || '', Validators.pattern(/^$|^([01]?\d|2[0-3]):[0-5]\d$/)),
            timeZone: this.ngFormBuilder.control(options?.timeZone || '', (c) => {
                const v = (c.value || '').trim();
                if (!v) return null;
                try { new Intl.DateTimeFormat('en-US', { timeZone: v }); return null; } catch { return { timeZone: true }; }
            }),
            showListenersCount: this.ngFormBuilder.control(options?.showListenersCount),
            sortTalkgroups: this.ngFormBuilder.control(options?.sortTalkgroups),
            time12hFormat: this.ngFormBuilder.control(options?.time12hFormat),
            radioReferenceEnabled: this.ngFormBuilder.control(options?.radioReferenceEnabled),
            radioReferenceUsername: this.ngFormBuilder.control(options?.radioReferenceUsername || ''),
            radioReferencePassword: this.ngFormBuilder.control(options?.radioReferencePassword || ''),
            radioReferenceAPIKey: this.ngFormBuilder.control(options?.radioReferenceAPIKey || ''),
            userRegistrationEnabled: this.ngFormBuilder.control(options?.userRegistrationEnabled),
            requireListenerSignIn: this.ngFormBuilder.control(options?.requireListenerSignIn ?? false),
            recordListenerVisits: this.ngFormBuilder.control(options?.recordListenerVisits ?? false),
            publicRegistrationEnabled: this.ngFormBuilder.control(options?.publicRegistrationEnabled ?? true),
            publicRegistrationMode: this.ngFormBuilder.control(options?.publicRegistrationMode || 'both'),
            emailVerificationRequired: this.ngFormBuilder.control(options?.emailVerificationRequired ?? false),
            stripePaywallEnabled: this.ngFormBuilder.control(options?.stripePaywallEnabled),
            stripeAllowPromotionCodes: this.ngFormBuilder.control(!!options?.stripeAllowPromotionCodes),
            stripeCollectReferral: this.ngFormBuilder.control(!!options?.stripeCollectReferral),
            emailServiceEnabled: this.ngFormBuilder.control(options?.emailServiceEnabled),
            emailProvider: this.ngFormBuilder.control(options?.emailProvider || 'sendgrid'),
            emailSmtpFromEmail: this.ngFormBuilder.control(options?.emailSmtpFromEmail || ''),
            emailSmtpFromName: this.ngFormBuilder.control(options?.emailSmtpFromName || ''),
            emailSendGridApiKey: this.ngFormBuilder.control(options?.emailSendGridApiKey || ''),
            emailMailgunApiKey: this.ngFormBuilder.control(options?.emailMailgunApiKey || ''),
            emailMailgunDomain: this.ngFormBuilder.control(options?.emailMailgunDomain || ''),
            emailMailgunApiBase: this.ngFormBuilder.control(options?.emailMailgunApiBase || 'https://api.mailgun.net'),
            emailSmtpHost: this.ngFormBuilder.control(options?.emailSmtpHost || ''),
            emailSmtpPort: this.ngFormBuilder.control(options?.emailSmtpPort || 587),
            emailSmtpUsername: this.ngFormBuilder.control(options?.emailSmtpUsername || ''),
            emailSmtpPassword: this.ngFormBuilder.control(options?.emailSmtpPassword || ''),
            emailSmtpUseTLS: this.ngFormBuilder.control(options?.emailSmtpUseTLS ?? true),
            emailSmtpSkipVerify: this.ngFormBuilder.control(options?.emailSmtpSkipVerify || false),
            emailLogoFilename: this.ngFormBuilder.control(options?.emailLogoFilename || ''),
            emailLogoBorderRadius: this.ngFormBuilder.control(options?.emailLogoBorderRadius || '0px'),
            faviconFilename: this.ngFormBuilder.control(options?.faviconFilename || ''),
            stripePublishableKey: this.ngFormBuilder.control(options?.stripePublishableKey),
            stripeSecretKey: this.ngFormBuilder.control(options?.stripeSecretKey),
            stripeWebhookSecret: this.ngFormBuilder.control(options?.stripeWebhookSecret),
            stripeBillingPortalConfigurationId: this.ngFormBuilder.control(options?.stripeBillingPortalConfigurationId || ''),
            stripeGracePeriodDays: this.ngFormBuilder.control(options?.stripeGracePeriodDays || 0, [Validators.min(0)]),
            baseUrl: this.ngFormBuilder.control(options?.baseUrl),
            adminLocalhostOnly: this.ngFormBuilder.control(options?.adminLocalhostOnly ?? false),
            adminPasswordLoginDisabled: this.ngFormBuilder.control(options?.adminPasswordLoginDisabled ?? false),
            transcriptionEnabled: this.ngFormBuilder.control(transcriptionConfig?.enabled || false),
            transcriptionConfig: this.ngFormBuilder.group({
                enabled: this.ngFormBuilder.control(transcriptionConfig?.enabled || false),
                provider: this.ngFormBuilder.control(transcriptionConfig?.provider || 'whisper-api'),
                backupProvider: this.ngFormBuilder.control(transcriptionConfig?.backupProvider || ''),
                language: this.ngFormBuilder.control(transcriptionConfig?.language || 'en'),
                prompt: this.ngFormBuilder.control(transcriptionConfig?.prompt || ''),
                workerPoolSize: this.ngFormBuilder.control(transcriptionConfig?.workerPoolSize || 1, [Validators.min(1), Validators.max(10)]), // Default 1 for safety; configurable by user
                minCallDuration: this.ngFormBuilder.control(transcriptionConfig?.minCallDuration || 0, [Validators.min(0)]),
                transcribeAllCalls: this.ngFormBuilder.control(transcriptionConfig?.transcribeAllCalls || false),
                timeoutSeconds: this.ngFormBuilder.control(transcriptionConfig?.timeoutSeconds || 0, [Validators.min(0)]),
                whisperAPIURL: this.ngFormBuilder.control(transcriptionConfig?.whisperAPIURL || 'http://localhost:8000'),
                whisperAPIKey: this.ngFormBuilder.control(transcriptionConfig?.whisperAPIKey || ''),
                whisperAPIModel: this.ngFormBuilder.control(transcriptionConfig?.whisperAPIModel || 'whisper-1'),
                azureKey: this.ngFormBuilder.control(transcriptionConfig?.azureKey || ''),
                azureRegion: this.ngFormBuilder.control(transcriptionConfig?.azureRegion || 'eastus'),
                googleAPIKey: this.ngFormBuilder.control(transcriptionConfig?.googleAPIKey || ''),
                googleCredentials: this.ngFormBuilder.control(transcriptionConfig?.googleCredentials || ''),
                geminiAPIKey: this.ngFormBuilder.control(transcriptionConfig?.geminiAPIKey || ''),
                geminiModel: this.ngFormBuilder.control(transcriptionConfig?.geminiModel || 'gemini-3.1-flash-lite'),
                assemblyAIKey: this.ngFormBuilder.control(transcriptionConfig?.assemblyAIKey || ''),
                assemblyAISpeechModel: this.ngFormBuilder.control(
                    // Deprecated pin — show blank so we follow AssemblyAI's current default.
                    (transcriptionConfig?.assemblyAISpeechModel === 'universal-3-pro'
                        ? ''
                        : (transcriptionConfig?.assemblyAISpeechModel || '')),
                ),
                assemblyAIWordBoost: this.ngFormBuilder.control(
                    (transcriptionConfig?.assemblyAIWordBoost || []).join('\n')
                ),
                cloudflareAccountID: this.ngFormBuilder.control(transcriptionConfig?.cloudflareAccountID || ''),
                cloudflareAPIToken: this.ngFormBuilder.control(transcriptionConfig?.cloudflareAPIToken || ''),
                cloudflareModel: this.ngFormBuilder.control(transcriptionConfig?.cloudflareModel || '@cf/openai/whisper-large-v3-turbo'),
                hallucinationPatterns: this.ngFormBuilder.control(
                    (transcriptionConfig?.hallucinationPatterns || []).join('\n')
                ),
                hallucinationDetectionMode: this.ngFormBuilder.control(transcriptionConfig?.hallucinationDetectionMode || 'off'),
                hallucinationMinOccurrences: this.ngFormBuilder.control(transcriptionConfig?.hallucinationMinOccurrences || 5, [Validators.min(1)]),
                hallucinationConfidenceThreshold: this.ngFormBuilder.control(
                    transcriptionConfig?.hallucinationConfidenceThreshold ?? 0.6,
                    [Validators.min(0), Validators.max(1)],
                ),
                profanityFilterEnabled: this.ngFormBuilder.control(transcriptionConfig?.profanityFilterEnabled ?? true),
                profanityFilterExtraWords: this.ngFormBuilder.control(
                    (transcriptionConfig?.profanityFilterExtraWords || []).join('\n')
                ),
            }),
            alertRetentionDays: this.ngFormBuilder.control(options?.alertRetentionDays || 30, [Validators.min(0)]),
            systemHealthAlertsEnabled: this.ngFormBuilder.control(options?.systemHealthAlertsEnabled ?? false),
            transcriptionFailureAlertsEnabled: this.ngFormBuilder.control(options?.transcriptionFailureAlertsEnabled ?? false),
            transcriptionFailureThreshold: this.ngFormBuilder.control(options?.transcriptionFailureThreshold || 5, [Validators.min(1)]),
            transcriptionFailureTimeWindow: this.ngFormBuilder.control(options?.transcriptionFailureTimeWindow || 24, [Validators.min(1)]),
            transcriptionFailureRepeatMinutes: this.ngFormBuilder.control(options?.transcriptionFailureRepeatMinutes || 60, [Validators.min(15)]),
            toneDetectionAlertsEnabled: this.ngFormBuilder.control(options?.toneDetectionAlertsEnabled ?? false),
            toneDetectionIssueThreshold: this.ngFormBuilder.control(options?.toneDetectionIssueThreshold || 10, [Validators.min(1)]),
            toneDetectionTimeWindow: this.ngFormBuilder.control(options?.toneDetectionTimeWindow || 24, [Validators.min(1)]),
            toneDetectionRepeatMinutes: this.ngFormBuilder.control(options?.toneDetectionRepeatMinutes || 60, [Validators.min(15)]),
            noAudioAlertsEnabled: this.ngFormBuilder.control(options?.noAudioAlertsEnabled ?? false),
            noAudioThresholdMinutes: this.ngFormBuilder.control(options?.noAudioThresholdMinutes || 60, [Validators.min(5)]),
            noAudioMultiplier: this.ngFormBuilder.control(options?.noAudioMultiplier || 3.0, [Validators.min(1.1), Validators.max(10)]),
            noAudioHistoricalDataDays: this.ngFormBuilder.control(options?.noAudioHistoricalDataDays || 7, [Validators.min(1), Validators.max(90)]),
            noAudioTimeWindow: this.ngFormBuilder.control(options?.noAudioTimeWindow || 12, [Validators.min(1)]),
            noAudioRepeatMinutes: this.ngFormBuilder.control(options?.noAudioRepeatMinutes || 120, [Validators.min(15)]),
            relayServerURL: this.ngFormBuilder.control(RELAY_SERVER_URL), // Hardcoded
            relayServerAPIKey: this.ngFormBuilder.control(options?.relayServerAPIKey || ''),
            audioEncryptionEnabled: this.ngFormBuilder.control(options?.audioEncryptionEnabled ?? false),
            rateLimitingEnabled: this.ngFormBuilder.control(!!(options?.maxDownloadsPerWindow && options.maxDownloadsPerWindow > 0)),
            maxDownloadsPerWindow: this.ngFormBuilder.control(options?.maxDownloadsPerWindow || 100, [Validators.min(1)]),
            downloadWindowMinutes: this.ngFormBuilder.control(options?.downloadWindowMinutes || 60, [Validators.min(1), Validators.max(60)]),
            configSyncEnabled: this.ngFormBuilder.control(options?.configSyncEnabled || false),
            configSyncPath: this.ngFormBuilder.control(options?.configSyncPath || ''),
            configSyncFileName: this.ngFormBuilder.control(options?.configSyncFileName || 'ThinLineRadioV7-config.json'),
            turnstileEnabled: this.ngFormBuilder.control(options?.turnstileEnabled || false),
            turnstileSiteKey: this.ngFormBuilder.control(options?.turnstileSiteKey || ''),
            turnstileSecretKey: this.ngFormBuilder.control(options?.turnstileSecretKey || ''),
            // Centralized Management Integration
            centralManagementEnabled: this.ngFormBuilder.control(options?.centralManagementEnabled || false),
            centralManagementURL: this.ngFormBuilder.control(options?.centralManagementURL || ''),
            centralManagementAPIKey: this.ngFormBuilder.control(options?.centralManagementAPIKey || ''),
            centralManagementServerName: this.ngFormBuilder.control(options?.centralManagementServerName || ''),
            centralManagementServerID: this.ngFormBuilder.control(options?.centralManagementServerID || ''),
            audioStorage: this.ngFormBuilder.group({
                mode: this.ngFormBuilder.control(options?.audioStorage?.mode || 'database'),
                path: this.ngFormBuilder.control(options?.audioStorage?.path || ''),
                s3Endpoint: this.ngFormBuilder.control(options?.audioStorage?.s3Endpoint || ''),
                s3Region: this.ngFormBuilder.control(options?.audioStorage?.s3Region || ''),
                s3Bucket: this.ngFormBuilder.control(options?.audioStorage?.s3Bucket || ''),
                s3Prefix: this.ngFormBuilder.control(options?.audioStorage?.s3Prefix || ''),
                s3AccessKey: this.ngFormBuilder.control(options?.audioStorage?.s3AccessKey || ''),
                s3SecretKey: this.ngFormBuilder.control(options?.audioStorage?.s3SecretKey || ''),
                s3PathStyle: this.ngFormBuilder.control(options?.audioStorage?.s3PathStyle ?? false),
                s3CacheMB: this.ngFormBuilder.control(options?.audioStorage?.s3CacheMB ?? 64, [Validators.min(0), Validators.max(4096)]),
            }),
            openAIIntegration: this.ngFormBuilder.group({
                baseUrl: this.ngFormBuilder.control(
                    options?.openAIIntegration?.baseUrl
                    || options?.autoLearnToneSetConfig?.openAIAPIURL
                    || 'https://api.openai.com',
                ),
                apiKey: this.ngFormBuilder.control(
                    options?.openAIIntegration?.apiKey
                    || options?.autoLearnToneSetConfig?.openAIAPIKey
                    || '',
                ),
                model: this.ngFormBuilder.control(
                    options?.openAIIntegration?.model || 'gpt-5.4-mini',
                ),
                assistantModel: this.ngFormBuilder.control(options?.openAIIntegration?.assistantModel || ''),
            }),
            autoLearnToneSetConfig: this.ngFormBuilder.group({
                aToneMinDuration: this.ngFormBuilder.control(options?.autoLearnToneSetConfig?.aToneMinDuration ?? 0.5, [Validators.min(0.1)]),
                aToneMaxDuration: this.ngFormBuilder.control(options?.autoLearnToneSetConfig?.aToneMaxDuration ?? 1.2, [Validators.min(0.1)]),
                bToneMinDuration: this.ngFormBuilder.control(options?.autoLearnToneSetConfig?.bToneMinDuration ?? 1.5, [Validators.min(0.1)]),
                bToneMaxDuration: this.ngFormBuilder.control(options?.autoLearnToneSetConfig?.bToneMaxDuration ?? 3.3, [Validators.min(0.1)]),
                longToneMinDuration: this.ngFormBuilder.control(options?.autoLearnToneSetConfig?.longToneMinDuration ?? 6, [Validators.min(1)]),
                longToneMaxDuration: this.ngFormBuilder.control(options?.autoLearnToneSetConfig?.longToneMaxDuration ?? 0, [Validators.min(0)]),
                callsRequired: this.ngFormBuilder.control(options?.autoLearnToneSetConfig?.callsRequired ?? 3, [Validators.min(2)]),
                frequencyToleranceHz: this.ngFormBuilder.control(options?.autoLearnToneSetConfig?.frequencyToleranceHz ?? 20, [Validators.min(1)]),
            }),
        });
    }

    newSiteForm(site?: Site): FormGroup {
        return this.ngFormBuilder.group({
            id: this.ngFormBuilder.control(site?.id),
            label: this.ngFormBuilder.control(site?.label, Validators.required),
            order: this.ngFormBuilder.control(site?.order),
            siteRef: this.ngFormBuilder.control(site?.siteRef, [Validators.required, this.validateSiteRef()]),
            rfss: this.ngFormBuilder.control(site?.rfss, [Validators.min(0)]),
            frequencies: this.ngFormBuilder.array(site?.frequencies?.map(f => this.ngFormBuilder.control(f, [Validators.min(0)])) || []),
        });
    }

    newSystemForm(system?: System, skipTalkgroups = false, skipUnits = false): FormGroup {
        return this.ngFormBuilder.group({
            id: this.ngFormBuilder.control(system?.id),
            alert: this.ngFormBuilder.control(system?.alert),
            autoPopulate: this.ngFormBuilder.control(system?.autoPopulate),
            blacklists: this.ngFormBuilder.control(system?.blacklists, this.validateBlacklists()),
            delay: this.ngFormBuilder.control(system?.delay),
            label: this.ngFormBuilder.control(system?.label, Validators.required),
            led: this.ngFormBuilder.control(system?.led || ''),
            order: this.ngFormBuilder.control(system?.order),
            sites: this.ngFormBuilder.array(system?.sites?.map((site) => this.newSiteForm(site)) || []),
            systemRef: this.ngFormBuilder.control(system?.systemRef, [Validators.required, Validators.min(1), this.validateSystemRef()]),
            talkgroups: skipTalkgroups ? this.ngFormBuilder.array([]) : this.ngFormBuilder.array(system?.talkgroups?.map((talkgroup) => this.newTalkgroupForm(talkgroup)) || []),
            type: this.ngFormBuilder.control(system?.type || ''),
            units: skipUnits ? this.ngFormBuilder.array([]) : this.ngFormBuilder.array(system?.units?.map((unit) => this.newUnitForm(unit)) || []),
            noAudioAlertsEnabled: this.ngFormBuilder.control(system?.noAudioAlertsEnabled !== false),
            noAudioThresholdMinutes: this.ngFormBuilder.control(system?.noAudioThresholdMinutes || 30),
            retentionDays: this.ngFormBuilder.control(system?.retentionDays ?? 0, [Validators.min(0)]),
            duplicateDetectionEnabled: this.ngFormBuilder.control(system?.duplicateDetectionEnabled !== false),
            alertsEnabled: this.ngFormBuilder.control(system?.alertsEnabled !== false),
            autoPopulateAlertsEnabled: this.ngFormBuilder.control(system?.autoPopulateAlertsEnabled !== false),
            autoPopulateUnits: this.ngFormBuilder.control(system?.autoPopulateUnits === true),
            transcriptionPrompt: this.ngFormBuilder.control(system?.transcriptionPrompt || ''),
            autoLearnToneSets: this.ngFormBuilder.control(system?.autoLearnToneSets || false),
            autoLearnToneSetsTagIds: this.ngFormBuilder.control(system?.autoLearnToneSetsTagIds || []),
            autoLearnToneSetsAutoOffDays: this.ngFormBuilder.control(system?.autoLearnToneSetsAutoOffDays || 0, [Validators.min(0)]),
            autoLearnToneSetsExpiresAt: this.ngFormBuilder.control(system?.autoLearnToneSetsExpiresAt || 0),
            bulkToneDetectionEnabled: this.ngFormBuilder.control(system?.bulkToneDetectionEnabled || false),
            bulkToneDetectionTagIds: this.ngFormBuilder.control(system?.bulkToneDetectionTagIds || []),
            bulkToneDetectionAutoOffDays: this.ngFormBuilder.control(system?.bulkToneDetectionAutoOffDays || 0, [Validators.min(0)]),
            bulkToneDetectionExpiresAt: this.ngFormBuilder.control(system?.bulkToneDetectionExpiresAt || 0),
            autoLearnUnitAliases: this.ngFormBuilder.control(system?.autoLearnUnitAliases || false),
            autoLearnUnitAliasesTagIds: this.ngFormBuilder.control(system?.autoLearnUnitAliasesTagIds || []),
            autoLearnUnitAliasesAutoOffDays: this.ngFormBuilder.control(system?.autoLearnUnitAliasesAutoOffDays || 0, [Validators.min(0)]),
            autoLearnUnitAliasesExpiresAt: this.ngFormBuilder.control(system?.autoLearnUnitAliasesExpiresAt || 0),
            incidentMapping: this.newIncidentMappingForm(system?.incidentMapping, { inherit: false }),
            isMain: this.ngFormBuilder.control(system?.isMain === true),
            parentIds: this.ngFormBuilder.control(system?.parentIds || []),
            talkgroupNetworks: this.ngFormBuilder.control(system?.talkgroupNetworks || {}),
            radioReference: this.ngFormBuilder.control(system?.radioReference || null),
        });
    }

    newIncidentMappingForm(cfg?: IncidentMappingConfig, defaults?: { inherit?: boolean }): FormGroup {
        const inheritDefault = defaults?.inherit ?? false;
        return this.ngFormBuilder.group({
            enabled: this.ngFormBuilder.control(cfg?.enabled ?? false),
            inherit: this.ngFormBuilder.control(cfg?.inherit ?? inheritDefault),
            geoCity: this.ngFormBuilder.control(cfg?.geoCity ?? ''),
            geoLat: this.ngFormBuilder.control(cfg?.geoLat ?? 0),
            geoLon: this.ngFormBuilder.control(cfg?.geoLon ?? 0),
            geoRadiusMiles: this.ngFormBuilder.control(cfg?.geoRadiusMiles ?? 25),
            locationContext: this.ngFormBuilder.control(cfg?.locationContext ?? ''),
            extractAddressWithGemini: this.ngFormBuilder.control(cfg?.extractAddressWithGemini ?? false),
            pinCounties: this.ngFormBuilder.control(cfg?.pinCounties ?? []),
        });
    }

    /** An additional tone pattern on a tone set: a tone pair (A/B), a long tone, or an alert tone. */
    newTonePatternForm(pattern?: any): FormGroup {
        const kind = pattern?.alertTone ? 'alert'
            : pattern?.longTone && !pattern?.aTone && !pattern?.bTone ? 'long' : 'ab';
        return this.ngFormBuilder.group({
            kind: this.ngFormBuilder.control(kind),
            alertKind: this.ngFormBuilder.control(pattern?.alertTone?.kind ?? 'beeps'),
            alertFrequency: this.ngFormBuilder.control(pattern?.alertTone?.frequency ?? null),
            alertFrequency2: this.ngFormBuilder.control(pattern?.alertTone?.frequency2 ?? null),
            alertMinCount: this.ngFormBuilder.control(pattern?.alertTone?.minCount ?? null),
            aToneFrequency: this.ngFormBuilder.control(pattern?.aTone?.frequency ?? null),
            aToneMinDuration: this.ngFormBuilder.control(pattern?.aTone?.minDuration ?? null),
            aToneMaxDuration: this.ngFormBuilder.control(pattern?.aTone?.maxDuration ?? null),
            bToneFrequency: this.ngFormBuilder.control(pattern?.bTone?.frequency ?? null),
            bToneMinDuration: this.ngFormBuilder.control(pattern?.bTone?.minDuration ?? null),
            bToneMaxDuration: this.ngFormBuilder.control(pattern?.bTone?.maxDuration ?? null),
            longToneFrequency: this.ngFormBuilder.control(pattern?.longTone?.frequency ?? null),
            longToneMinDuration: this.ngFormBuilder.control(pattern?.longTone?.minDuration ?? null),
            longToneMaxDuration: this.ngFormBuilder.control(pattern?.longTone?.maxDuration ?? null),
        });
    }

    newTagForm(tag?: Tag): FormGroup {
        return this.ngFormBuilder.group({
            id: this.ngFormBuilder.control(tag?.id),
            alert: this.ngFormBuilder.control(tag?.alert || ''),
            label: this.ngFormBuilder.control(tag?.label, Validators.required),
            led: this.ngFormBuilder.control(tag?.led || ''),
            order: this.ngFormBuilder.control(tag?.order),
            color: this.ngFormBuilder.control(tag?.color || ''),
        });
    }

    newTalkgroupForm(talkgroup?: Talkgroup): FormGroup {
        // Build tone sets FormArray
        const toneSetsArray: FormArray = this.ngFormBuilder.array([]);
        if (talkgroup?.toneSets && Array.isArray(talkgroup.toneSets)) {
            talkgroup.toneSets.forEach((toneSet: any) => {
                const toneSetForm = this.ngFormBuilder.group({
                    id: this.ngFormBuilder.control(toneSet.id || this.generateToneSetId()),
                    label: this.ngFormBuilder.control(toneSet.label || ''),
                    aToneFrequency: this.ngFormBuilder.control(toneSet.aTone?.frequency || null),
                    aToneMinDuration: this.ngFormBuilder.control(toneSet.aTone?.minDuration || null),
                    aToneMaxDuration: this.ngFormBuilder.control(toneSet.aTone?.maxDuration || null),
                    bToneFrequency: this.ngFormBuilder.control(toneSet.bTone?.frequency || null),
                    bToneMinDuration: this.ngFormBuilder.control(toneSet.bTone?.minDuration || null),
                    bToneMaxDuration: this.ngFormBuilder.control(toneSet.bTone?.maxDuration || null),
                    longToneFrequency: this.ngFormBuilder.control(toneSet.longTone?.frequency || null),
                    longToneMinDuration: this.ngFormBuilder.control(toneSet.longTone?.minDuration || null),
                    longToneMaxDuration: this.ngFormBuilder.control(toneSet.longTone?.maxDuration || null),
                    tolerance: this.ngFormBuilder.control(toneSet.tolerance || 10),
                    // ThinLine 911 downstream forwarding (per tone set)
                    downstreamEnabled: this.ngFormBuilder.control(toneSet.downstreamEnabled || false),
                    keywordsText: this.ngFormBuilder.control(Array.isArray((toneSet as any).keywords) ? (toneSet as any).keywords.join(', ') : ''),
                    keywordFallbackAll: this.ngFormBuilder.control((toneSet as any).keywordFallbackAll || false),
                    downstreamURL: this.ngFormBuilder.control(toneSet.downstreamURL || ''),
                    downstreamAPIKey: this.ngFormBuilder.control(toneSet.downstreamAPIKey || ''),
                    geoCity: this.ngFormBuilder.control(toneSet.geoCity || ''),
                    geoLat: this.ngFormBuilder.control(toneSet.geoLat ?? null),
                    geoLon: this.ngFormBuilder.control(toneSet.geoLon ?? null),
                    geoRadiusMiles: this.ngFormBuilder.control(toneSet.geoRadiusMiles ?? null),
                    locationContext: this.ngFormBuilder.control(toneSet.locationContext || ''),
                    t911State: this.ngFormBuilder.control(toneSet.t911Location?.state || ''),
                    t911County: this.ngFormBuilder.control(toneSet.t911Location?.county || ''),
                    t911City: this.ngFormBuilder.control(toneSet.t911Location?.city || ''),
                    patterns: this.ngFormBuilder.array(
                        (Array.isArray(toneSet.patterns) ? toneSet.patterns : []).map((p: any) => this.newTonePatternForm(p)),
                    ),
                });
                toneSetsArray.push(toneSetForm as any);
            });
        }
        
        return this.ngFormBuilder.group({
            id: this.ngFormBuilder.control(talkgroup?.id),
            alert: this.ngFormBuilder.control(talkgroup?.alert),
            delay: this.ngFormBuilder.control(talkgroup?.delay),
            frequency: this.ngFormBuilder.control(talkgroup?.frequency, Validators.min(0)),
            groupIds: this.ngFormBuilder.control(
                Array.isArray(talkgroup?.groupIds) ? talkgroup!.groupIds : [],
                [Validators.required, this.validateGroup()],
            ),
            label: this.ngFormBuilder.control(talkgroup?.label, Validators.required),
            led: this.ngFormBuilder.control(talkgroup?.led || ''),
            name: this.ngFormBuilder.control(talkgroup?.name, Validators.required),
            order: this.ngFormBuilder.control(talkgroup?.order),
            tagId: this.ngFormBuilder.control(talkgroup?.tagId, [Validators.required, this.validateTag()]),
            talkgroupRef: this.ngFormBuilder.control(talkgroup?.talkgroupRef, [Validators.required, Validators.min(1), this.validateTalkgroupRef()]),
            type: this.ngFormBuilder.control(talkgroup?.type || ''),
            toneDetectionEnabled: this.ngFormBuilder.control(talkgroup?.toneDetectionEnabled || false),
            toneSets: toneSetsArray,
            // Per-channel ThinLine 911 forwarding
            toneDownstreamEnabled: this.ngFormBuilder.control(talkgroup?.toneDownstreamEnabled || false),
            toneDownstreamURL: this.ngFormBuilder.control(talkgroup?.toneDownstreamURL || ''),
            toneDownstreamAPIKey: this.ngFormBuilder.control(talkgroup?.toneDownstreamAPIKey || ''),
            alertCooldownSeconds: this.ngFormBuilder.control(talkgroup?.alertCooldownSeconds || 0, Validators.min(0)),
            linkedVoiceTalkgroupRef: this.ngFormBuilder.control(talkgroup?.linkedVoiceTalkgroupRef || 0, Validators.min(0)),
            linkedVoiceWindowSeconds: this.ngFormBuilder.control(talkgroup?.linkedVoiceWindowSeconds || 0, Validators.min(0)),
            linkedVoiceMinDurationSeconds: this.ngFormBuilder.control(talkgroup?.linkedVoiceMinDurationSeconds || 0, Validators.min(0)),
            alertsEnabled: this.ngFormBuilder.control(talkgroup?.alertsEnabled !== false), // Default to true
            transcriptionPrompt: this.ngFormBuilder.control(talkgroup?.transcriptionPrompt || ''),
            autoLearnToneSets: this.ngFormBuilder.control(talkgroup?.autoLearnToneSets || false),
            autoLearnUnitAliases: this.ngFormBuilder.control(talkgroup?.autoLearnUnitAliases || false),
            alertingTalkgroup: this.ngFormBuilder.control(talkgroup?.alertingTalkgroup || false),
            alertEveryCall: this.ngFormBuilder.control(talkgroup?.alertEveryCall !== false),
            hidden: this.ngFormBuilder.control(talkgroup?.hidden || false),
            transcriptionExclude: this.ngFormBuilder.control(talkgroup?.transcriptionExclude || false),
            transcribeOnToneOnly: this.ngFormBuilder.control(talkgroup?.transcribeOnToneOnly || false),
            duplicateDetectionExclude: this.ngFormBuilder.control(talkgroup?.duplicateDetectionExclude || false),
            retentionDays: this.ngFormBuilder.control(talkgroup?.retentionDays ?? 0, [Validators.min(0)]),
            incidentMapping: this.newIncidentMappingForm(talkgroup?.incidentMapping, { inherit: true }),
        });
    }

    async getMappingConfig(): Promise<MappingIntegrationConfig> {
        return firstValueFrom(this.ngHttpClient.get<MappingIntegrationConfig>(
            `${window.location.origin}/api/admin/mapping/config`,
            { headers: this.getHeaders() },
        ));
    }

    async saveMappingConfig(config: MappingIntegrationConfig): Promise<void> {
        await firstValueFrom(this.ngHttpClient.put(
            `${window.location.origin}/api/admin/mapping/config`,
            config,
            { headers: this.getHeaders() },
        ));
    }

    async getMappingData(systemId: number, talkgroupId?: number): Promise<MappingDataResponse> {
        let url = `${window.location.origin}/api/admin/mapping/data?systemId=${systemId}`;
        if (talkgroupId && talkgroupId > 0) {
            url += `&talkgroupId=${talkgroupId}`;
        }
        return firstValueFrom(this.ngHttpClient.get<MappingDataResponse>(url, { headers: this.getHeaders() }));
    }

    async addMappingRow(
        systemId: number,
        kind: 'street' | 'correction' | 'place',
        body: Record<string, unknown>,
        talkgroupId?: number,
    ): Promise<void> {
        let url = `${window.location.origin}/api/admin/mapping/data?systemId=${systemId}`;
        if (talkgroupId && talkgroupId > 0) {
            url += `&talkgroupId=${talkgroupId}`;
        }
        await firstValueFrom(this.ngHttpClient.post(url, { kind, ...body }, { headers: this.getHeaders() }));
    }

    async deleteMappingRow(kind: 'street' | 'correction' | 'place', id: number): Promise<void> {
        const url = `${window.location.origin}/api/admin/mapping/data?kind=${kind}&id=${id}`;
        await firstValueFrom(this.ngHttpClient.delete(url, { headers: this.getHeaders() }));
    }

    async startBoundaryImport(body: {
        stateFips: string[];
        layers: string[];
        replaceExisting?: boolean;
    }): Promise<{ status: string }> {
        return firstValueFrom(this.ngHttpClient.post<{ status: string }>(
            `${window.location.origin}/api/admin/mapping/import-boundaries`,
            body,
            { headers: this.getHeaders() },
        ));
    }

    async getBoundaryImportStatus(): Promise<MappingBoundaryImportStatus> {
        return firstValueFrom(this.ngHttpClient.get<MappingBoundaryImportStatus>(
            `${window.location.origin}/api/admin/mapping/import-boundaries/status`,
            { headers: this.getHeaders() },
        ));
    }

    async getBoundaryStats(): Promise<MappingBoundaryStats> {
        return firstValueFrom(this.ngHttpClient.get<MappingBoundaryStats>(
            `${window.location.origin}/api/admin/mapping/boundaries/stats`,
            { headers: this.getHeaders() },
        ));
    }

    async getMappingCounties(): Promise<MappingCounty[]> {
        return firstValueFrom(this.ngHttpClient.get<MappingCounty[]>(
            `${window.location.origin}/api/admin/mapping/counties`,
            { headers: this.getHeaders() },
        ));
    }

    async deleteAllBoundaries(): Promise<void> {
        await firstValueFrom(this.ngHttpClient.delete(
            `${window.location.origin}/api/admin/mapping/boundaries`,
            { headers: this.getHeaders() },
        ));
    }

    async listToneSetLocations(systemId: number): Promise<MappingToneSetLocationList> {
        return firstValueFrom(this.ngHttpClient.get<MappingToneSetLocationList>(
            `${window.location.origin}/api/admin/mapping/tone-set-locations?systemId=${systemId}`,
            { headers: this.getHeaders() },
        ));
    }

    async applyToneSetLocations(systemId: number, toneSets: MappingToneSetLocationApply[]): Promise<MappingToneSetLocationApplyResult> {
        return firstValueFrom(this.ngHttpClient.post<MappingToneSetLocationApplyResult>(
            `${window.location.origin}/api/admin/mapping/apply-tone-set-locations`,
            { systemId, toneSets },
            { headers: this.getHeaders() },
        ).pipe(timeout(60000)));
    }

    async suggestToneSetLocations(systemId: number, onlyEmpty = true): Promise<MappingToneSetLocationSuggestResult> {
        return firstValueFrom(this.ngHttpClient.post<MappingToneSetLocationSuggestResult>(
            `${window.location.origin}/api/admin/mapping/suggest-tone-set-locations`,
            { systemId, onlyEmpty },
            { headers: this.getHeaders() },
        ).pipe(timeout(120000)));
    }

    async listTalkgroupLocations(systemId: number): Promise<MappingTalkgroupLocationList> {
        return firstValueFrom(this.ngHttpClient.get<MappingTalkgroupLocationList>(
            `${window.location.origin}/api/admin/mapping/talkgroup-locations?systemId=${systemId}`,
            { headers: this.getHeaders() },
        ));
    }

    async applyTalkgroupLocations(systemId: number, talkgroups: MappingTalkgroupLocationApply[]): Promise<MappingTalkgroupLocationApplyResult> {
        return firstValueFrom(this.ngHttpClient.post<MappingTalkgroupLocationApplyResult>(
            `${window.location.origin}/api/admin/mapping/apply-talkgroup-locations`,
            { systemId, talkgroups },
            { headers: this.getHeaders() },
        ).pipe(timeout(60000)));
    }

    async suggestTalkgroupLocations(
        systemId: number,
        onlyEmpty = true,
        talkgroupIds?: number[],
    ): Promise<MappingTalkgroupLocationSuggestResult> {
        return firstValueFrom(this.ngHttpClient.post<MappingTalkgroupLocationSuggestResult>(
            `${window.location.origin}/api/admin/mapping/suggest-talkgroup-locations`,
            { systemId, onlyEmpty, talkgroupIds: talkgroupIds?.length ? talkgroupIds : undefined },
            { headers: this.getHeaders() },
        ).pipe(timeout(180000)));
    }

    async getMappingDiagnostics(params?: {
        systemId?: number;
        talkgroupId?: number;
        reason?: string;
        status?: string;
        since?: number;
        until?: number;
        limit?: number;
    }): Promise<MappingDiagnosticsResponse> {
        const q = new URLSearchParams();
        if (params?.systemId) {
            q.set('systemId', String(params.systemId));
        }
        if (params?.talkgroupId) {
            q.set('talkgroupId', String(params.talkgroupId));
        }
        if (params?.reason) {
            q.set('reason', params.reason);
        }
        if (params?.status) {
            q.set('status', params.status);
        }
        if (params?.since) {
            q.set('since', String(params.since));
        }
        if (params?.until) {
            q.set('until', String(params.until));
        }
        if (params?.limit) {
            q.set('limit', String(params.limit));
        }
        const qs = q.toString();
        return firstValueFrom(this.ngHttpClient.get<MappingDiagnosticsResponse>(
            `${window.location.origin}/api/admin/mapping/diagnostics${qs ? `?${qs}` : ''}`,
            { headers: this.getHeaders() },
        ));
    }

    async regeocodeCall(callId: number): Promise<{ status: string }> {
        return firstValueFrom(this.ngHttpClient.post<{ status: string }>(
            `${window.location.origin}/api/admin/mapping/regeocode/${callId}`,
            {},
            { headers: this.getHeaders() },
        ));
    }

    async batchRegeocodeCalls(callIds: number[]): Promise<{ status: string; queued: number[]; failed: { callId: number; error: string }[] }> {
        return firstValueFrom(this.ngHttpClient.post<{ status: string; queued: number[]; failed: { callId: number; error: string }[] }>(
            `${window.location.origin}/api/admin/mapping/regeocode`,
            { callIds },
            { headers: this.getHeaders() },
        ));
    }

    importToneSets(format: 'twotone' | 'csv', content: string): Observable<ToneImportResponse> {
        return this.ngHttpClient.post<ToneImportResponse>(
            '/api/admin/tone-import',
            { format, content },
            { headers: this.getHeaders() },
        );
    }

    private t911Places?: Promise<T911PlaceState[]>;

    /** ThinLine 911's state/county/city list, loaded through this server. */
    getT911Places(): Promise<T911PlaceState[]> {
        if (!this.t911Places) {
            const p = firstValueFrom(this.ngHttpClient.get<T911PlaceState[]>(
                '/api/admin/t911-places',
                { headers: this.getHeaders() },
            ));
            p.catch(() => { this.t911Places = undefined; });
            this.t911Places = p;
        }
        return this.t911Places;
    }

    analyzeToneHistory(systemId: number, talkgroupId: number, limit = 200, hours = 168): Observable<ToneHistoryAnalyzeResponse> {
        return this.ngHttpClient.post<ToneHistoryAnalyzeResponse>(
            '/api/admin/tone-history-analyze',
            { systemId, talkgroupId, limit, hours },
            { headers: this.getHeaders() },
        ).pipe(timeout(900000));
    }

    getAudioStorageStatus(counts = false): Observable<AudioStorageStatus> {
        return this.ngHttpClient.get<AudioStorageStatus>(
            '/api/admin/audio-storage',
            { headers: this.getHeaders(), params: counts ? { counts: 1 } : {} },
        );
    }

    testAudioStorage(config: AudioStorageOptions): Observable<AudioStorageTestResult> {
        return this.ngHttpClient.post<AudioStorageTestResult>('/api/admin/audio-storage/test', config, { headers: this.getHeaders() });
    }

    startAudioStorageMigration(): Observable<AudioMigrationStatus> {
        return this.ngHttpClient.post<AudioMigrationStatus>('/api/admin/audio-storage/migrate', {}, { headers: this.getHeaders() });
    }

    cancelAudioStorageMigration(): Observable<AudioMigrationStatus> {
        return this.ngHttpClient.delete<AudioMigrationStatus>('/api/admin/audio-storage/migrate', { headers: this.getHeaders() });
    }

    sweepAudioStorage(): Observable<{ started: boolean }> {
        return this.ngHttpClient.post<{ started: boolean }>('/api/admin/audio-storage/sweep', {}, { headers: this.getHeaders() });
    }

    getToneSetRecentCalls(systemId: number, talkgroupId: number, toneSetId: string, limit = 10): Observable<{ calls: ToneSetRecentCall[] }> {
        return this.ngHttpClient.post<{ calls: ToneSetRecentCall[] }>(
            '/api/admin/tone-set-recent-calls',
            { systemId, talkgroupId, toneSetId, limit },
            { headers: this.getHeaders() },
        );
    }

    getUnitAliasSuggestions(systemId: number, readyOnly = false): Observable<UnitAliasSuggestionsResponse> {
        const params: Record<string, string | number | boolean> = { systemId };
        if (readyOnly) {
            params['ready'] = 1;
        }
        return this.ngHttpClient.get<UnitAliasSuggestionsResponse>(
            '/api/admin/unit-alias-suggestions',
            { headers: this.getHeaders(), params },
        );
    }

    acceptUnitAliasSuggestion(candidateId: number, systemId: number, label?: string): Observable<void> {
        return this.ngHttpClient.post<void>(
            `/api/admin/unit-alias-suggestions/${candidateId}/accept`,
            { label: label || '' },
            { headers: this.getHeaders(), params: { systemId } },
        );
    }

    dismissUnitAliasSuggestion(candidateId: number, systemId: number): Observable<void> {
        return this.ngHttpClient.post<void>(
            `/api/admin/unit-alias-suggestions/${candidateId}/dismiss`,
            {},
            { headers: this.getHeaders(), params: { systemId } },
        );
    }

    scanUnitAliasHistory(systemId: number, hours = 168, limit = 200): Observable<UnitAliasScanResponse> {
        return this.ngHttpClient.post<UnitAliasScanResponse>(
            '/api/admin/unit-alias-history-scan',
            { systemId, hours, limit },
            { headers: this.getHeaders() },
        ).pipe(timeout(900000));
    }

    private generateToneSetId(): string {
        return `tone-set-${Date.now()}-${Math.random().toString(36).substr(2, 9)}`;
    }

    newUnitForm(unit?: Unit): FormGroup {
        return this.ngFormBuilder.group({
            id: this.ngFormBuilder.control(unit?.id),
            label: this.ngFormBuilder.control(unit?.label, Validators.required),
            order: this.ngFormBuilder.control(unit?.order),
            unitRef: this.ngFormBuilder.control(unit?.unitRef, [Validators.min(1), this.validateUnitRef()]),
            unitFrom: this.ngFormBuilder.control(unit?.unitFrom, [Validators.min(1), this.validateUnitFrom()]),
            unitTo: this.ngFormBuilder.control(unit?.unitTo, [Validators.min(1), this.validateUnitTo()])
        });
    }

    private configWebSocketClose(): void {
        if (this.configWebSocket instanceof WebSocket) {
            this.configWebSocket.onclose = null;
            this.configWebSocket.onmessage = null;
            this.configWebSocket.onopen = null;

            this.configWebSocket.close();

            this.configWebSocket = undefined;
        }
    }

    private configWebSocketReconnect(): void {
        this.configWebSocketClose();

        this.configWebSocketOpen();
    }

    private configWebSocketOpen(): void {
        if (!this.token || this.limited) {
            return;
        }

        const webSocketUrl = this.getConfigWebSocketUrl();

        this.configWebSocket = new WebSocket(webSocketUrl);

        this.configWebSocket.onclose = (ev: CloseEvent) => {
            if (ev.code === 1000) {
                this.token = '';

                this.event.emit({ authenticated: this.authenticated });
            } else {
                timer(2000).subscribe(() => this.configWebSocketReconnect());
            }
        };

        this.configWebSocket.onopen = () => {
            this.configWebSocket?.send(this.token);

            if (this.configWebSocket instanceof WebSocket) {
                this.configWebSocket.onmessage = (ev: MessageEvent<string>) => {
                    this.event.emit({ config: JSON.parse(ev.data) });
                }
            }
        }
    }

    private errorHandler(error: unknown): void {
        if (!(error instanceof HttpErrorResponse)) {
            return;
        }

        if (error.status === 401) {
            this.token = '';

            this.event.emit({ authenticated: this.authenticated });

            this.configWebSocketClose();

        } else {
            const detail = typeof error.error?.error === 'string' ? error.error.error : '';
            this.matSnackBar.open(detail || error.message, '', { duration: detail ? 10000 : 5000 });
        }
    }

    private getHeaders(): HttpHeaders {
        return new HttpHeaders({
            Authorization: this.token || '',
        });
    }

    public getAuthHeaders(): HttpHeaders {
        return this.getHeaders();
    }

    public getFetchHeaders(): Record<string, string> {
        const headers = this.getHeaders();
        const result: Record<string, string> = {};
        headers.keys().forEach(key => {
            result[key] = headers.get(key) || '';
        });
        return result;
    }

    /** Admin config WebSocket URL. On ng serve (port 42xx) connect to the Go
     *  server on :3000 — Vite does not reliably upgrade /api WebSockets. */
    private getConfigWebSocketUrl(): string {
        const httpUrl = this.getUrl(url.config);
        const { protocol, hostname, port } = window.location;
        if (/^42\d{2}$/.test(port)) {
            const parsed = new URL(httpUrl);
            const wsProtocol = protocol === 'https:' ? 'wss:' : 'ws:';
            return `${wsProtocol}//${hostname}:3000${parsed.pathname}${parsed.search}`;
        }
        return httpUrl.replace(/^http/, 'ws');
    }

    private getUrl(path: string): string {
        // FORCE REBUILD - URL duplication fix
        // Get the base URL without the current path
        const baseUrl = window.location.origin;
        
        // Construct the final URL
        let finalUrl;
        if (path.startsWith('/api/admin')) {
            finalUrl = `${baseUrl}${path}`;
        } else if (path.charAt(0) === '/') {
            finalUrl = `${baseUrl}/api/admin${path}`;
        } else {
            finalUrl = `${baseUrl}/api/admin/${path}`;
        }
        
        // Add timestamp to force cache refresh
        const timestamp = Date.now();
        // Check if the URL already has query parameters
        const separator = finalUrl.includes('?') ? '&' : '?';
        finalUrl = `${finalUrl}${separator}_t=${timestamp}`;
        
        return finalUrl;
    }

    private validateApikey(): ValidatorFn {
        return (control: AbstractControl): ValidationErrors | null => {
            if (typeof control.value !== 'string' || !control.value.length) {
                return null;
            }

            const apikeys: Apikey[] = control.parent?.parent?.getRawValue() || [];

            const count = apikeys.reduce((c, a) => c += a.key === control.value ? 1 : 0, 0);

            return count > 1 ? { duplicate: true } : null;
        };
    }

    private validateBlacklists(): ValidatorFn {
        return (control: AbstractControl): ValidationErrors | null => {
            return typeof control.value === 'string' && control.value.length ? /^[0-9]+(,[0-9]+)*$/.test(control.value) ? null : { invalid: true } : null;
        };
    }

    private validateDirectory(): ValidatorFn {
        return (control: AbstractControl): ValidationErrors | null => {
            if (typeof control.value !== 'string' || !control.value.length) {
                return null;
            }

            if (control.value.startsWith('\\')) {
                return { network: true }
            }

            const dirwatch: Dirwatch[] = control.parent?.parent?.getRawValue() || [];

            const count = dirwatch.reduce((c, a) => c += a.directory === control.value ? 1 : 0, 0);

            return count > 1 ? { duplicate: true } : null;
        };
    }

    private validateDirwatchSystemId(): ValidatorFn {
        return (control: AbstractControl): ValidationErrors | null => {
            const dirwatch = control.parent?.getRawValue() || {};

            const mask = dirwatch.mask || '';

            const type = dirwatch.type;

            if (['sdr-trunk', 'trunk-recorder'].includes(type)) {
                return null;
            }

            if (type === 'default' && /#SYS/.test(mask)) {
                return null;
            }

            return control.value !== null ? null : { required: true };
        };
    }

    private validateDirwatchTalkgroupId(): ValidatorFn {
        return (control: AbstractControl): ValidationErrors | null => {
            const dirwatch = control.parent?.getRawValue() || {};

            const mask = dirwatch.mask || '';

            const type = dirwatch.type;

            if (['sdr-trunk', 'trunk-recorder'].includes(type)) {
                return null;
            }

            if (type === 'default' && /#TG/.test(mask)) {
                return null;
            }

            return control.value !== null ? null : { required: true };
        };
    }

    private validateDownstreamUrl(): ValidatorFn {
        return (control: AbstractControl): ValidationErrors | null => {
            if (typeof control.value !== 'string' || !control.value.length) {
                return null;
            }

            const downstream: Downstream[] = control.parent?.parent?.getRawValue() || [];

            const count = downstream.reduce((c, a) => c += a.url === control.value ? 1 : 0, 0);

            return count > 1 ? { duplicate: true } : null;
        };
    }

    private validateExtension(): ValidatorFn {
        return (control: AbstractControl): ValidationErrors | null => {
            if (typeof control.value !== 'string' || !control.value.length) {
                return null;
            }

            return /^[0-9a-zA-Z]+$/.test(control.value) ? null : { invalid: true };
        };
    }

    private validateGroup(): ValidatorFn {
        return (control: AbstractControl): ValidationErrors | null => {
            const available: Array<number | undefined> =
                control.root.get('groups')?.value?.map((group: Group) => group.id) || [];
            // Groups form not ready yet — don't block save with a false invalid state.
            if (!available.length) {
                return null;
            }

            const value = control.value;
            if (Array.isArray(value)) {
                if (value.length === 0) {
                    return null; // empty handled by Validators.required
                }
                const ok = value.every((id: number) => available.includes(id));
                return ok ? null : { required: true };
            }

            if (typeof value !== 'number') {
                return null;
            }

            return available.includes(value) ? null : { required: true };
        };
    }

    private validateMask(): ValidatorFn {
        return (control: AbstractControl): ValidationErrors | null => {
            if (typeof control.value !== 'string') {
                return null;
            }

            const masks = ['#DATE', '#GROUP', '#HZ', '#KHZ', '#MHZ', '#SITE', '#SITELBL', '#SYS', '#SYSLBL', '#TAG', '#TG', '#TGAFS', '#TGHZ', '#TGKHZ', '#TGLBL', '#TGMHZ', '#TIME', '#UNIT', '#UNITLBL', '#ZTIME'];

            const metas = control.value.match(/(#[A-Z]+)/g) || [] as string[];

            const count = metas.reduce((c, m) => {
                if (masks.includes(m)) {
                    c++;
                }

                return c;
            }, 0);

            return count ? null : { invalid: true };
        };
    }

    private validateSiteRef(): ValidatorFn {
        return (control: AbstractControl): ValidationErrors | null => {
            if (control.value === null || control.value === '') {
                return null;
            }

            const sites: Site[] = control.parent?.parent?.getRawValue() || [];

            const count = sites.reduce((c, s) => c += s.siteRef === control.value ? 1 : 0, 0);

            return count > 1 ? { duplicate: true } : null;
        };
    }

    private validateSystemRef(): ValidatorFn {
        return (control: AbstractControl): ValidationErrors | null => {
            if (control.value === null || typeof control.value !== 'number') {
                return null;
            }

            const systems: System[] = control.parent?.parent?.getRawValue() || [];

            const count = systems.reduce((c, s) => c += control.value !== null && control.value > 0 && s.systemRef === control.value ? 1 : 0, 0);

            return count > 1 ? { duplicate: true } : null;
        };
    }

    private validateTag(): ValidatorFn {
        return (control: AbstractControl): ValidationErrors | null => {
            // If no value selected, let the required validator handle it
            if (control.value === null || control.value === undefined) {
                return null;
            }

            // If value is not a number, it's invalid (but let other validators handle it)
            if (typeof control.value !== 'number') {
                return null;
            }

            // Get all tag IDs from the config, filtering out undefined IDs (newly created tags)
            const tagsFormArray = control.root.get('tags');
            if (!tagsFormArray) {
                // If tags array doesn't exist yet, allow any value
                return null;
            }
            
            const tags = tagsFormArray.value || [];
            const tagIds = tags.map((tag: Tag) => tag.id).filter((id: number | undefined) => id !== undefined && id !== null);

            // If tagIds array is empty, allow any value (tags not loaded yet)
            if (!tagIds || tagIds.length === 0) {
                return null;
            }

            // Check if the selected tagId exists in the list of valid tag IDs
            return tagIds.includes(control.value) ? null : { required: true };
        };
    }

    private validateTalkgroupRef(): ValidatorFn {
        return (control: AbstractControl): ValidationErrors | null => {
            if (control.value === null || typeof control.value !== 'number') {
                return null;
            }

            const talkgroups: Talkgroup[] = control.parent?.parent?.getRawValue() || [];

            const count = talkgroups.reduce((c, t) => c += t.talkgroupRef === control.value ? 1 : 0, 0);

            return count > 1 ? { duplicate: true } : null;
        };
    }

    private validateUnitRef(): ValidatorFn {
        return (control: AbstractControl): ValidationErrors | null => {
            const unitRef = control.parent?.get('unitRef')?.value;

            const unitFrom = control.parent?.get('unitFrom')?.value;

            const unitTo = control.parent?.get('unitTo')?.value;

            const units: Unit[] = control.parent?.parent?.getRawValue() || [];

            const count = units.reduce((c, u) => c += u.unitRef === unitRef ? 1 : 0, 0);

            return unitRef === null && (unitFrom === null || unitTo === null)
                ? { required: true }
                : count > 1
                    ? { duplicate: true }
                    : null;
        };
    }

    private validateUnitFrom(): ValidatorFn {
        return (control: AbstractControl): ValidationErrors | null => {
            const unitFrom = control.value;

            const unitTo = control.parent?.get('unitTo')?.value;

            if (typeof unitFrom === 'number' && typeof unitTo === 'number' && unitFrom >= unitTo) {
                return { range: true };
            }

            setTimeout(() => {
                control.parent?.get('unitRef')?.updateValueAndValidity();
                control.parent?.get('unitTo')?.updateValueAndValidity();
            });

            return null;
        }
    }

    private validateUnitTo(): ValidatorFn {
        return (control: AbstractControl): ValidationErrors | null => {
            const unitFrom = control.parent?.get('unitFrom')?.value;

            const unitTo = control.value;

            if (typeof unitFrom === 'number' && typeof unitTo === 'number' && unitFrom >= unitTo) {
                return { range: true };
            }

            setTimeout(() => {
                control.parent?.get('unitRef')?.updateValueAndValidity();
                control.parent?.get('unitFrom')?.updateValueAndValidity();
            });

            return null;
        }
    }

    private validateUrl(): ValidatorFn {
        return (control: AbstractControl): ValidationErrors | null => {
            if (typeof control.value !== 'string' || !control.value.length) {
                return null;
            }

            return /^https?:\/\/.+$/.test(control.value) ? null : { invalid: true }
        };
    }


	async testRadioReferenceConnection(username: string): Promise<any> {
		try {
			const res = await firstValueFrom(this.ngHttpClient.post<any>(
				this.getUrl('/radioreference/test'),
				{ username },
				{ headers: this.getHeaders(), responseType: 'json' },
			));
			return res;
		} catch (error: any) {
			this.errorHandler(error);
			return { success: false, error: error.message };
		}
	}

	async searchRadioReferenceSystems(query: string): Promise<any> {
		try {
			const res = await firstValueFrom(this.ngHttpClient.post<any>(
				this.getUrl('/radioreference/search'),
				{ query },
				{ headers: this.getHeaders(), responseType: 'json' },
			));
			return res;
		} catch (error: any) {
			this.errorHandler(error);
			return { success: false, error: error.message };
		}
	}

	async importRadioReferenceData(systemID: number, importType: string, categoryID?: number, categoryName?: string): Promise<any> {
		try {
			const payload: any = { 
				systemID, 
				importType, 
				destinationType: 'system',
				loadAll: true  // Use non-streaming mode (streaming has flusher compatibility issues)
			};
			
			if (categoryID && categoryName) {
				payload.categoryID = categoryID;
				payload.categoryName = categoryName;
			}
			
			// Use a much longer timeout for large imports (15 minutes)
			const res = await firstValueFrom(this.ngHttpClient.post<any>(
				this.getUrl('/radioreference/import'),
				payload,
				{ 
					headers: this.getHeaders(), 
					responseType: 'json'
				},
			).pipe(
				// Set timeout to 15 minutes (900000ms) to match backend processing time
				timeout(900000)
			));
			return res;
		} catch (error: any) {
			this.errorHandler(error);
			return { success: false, error: error.message };
		}
	}

	// ---- Radio Reference dropdown endpoints ----
	async rrGetCountries(): Promise<any> {
		try {
			const res = await firstValueFrom(this.ngHttpClient.get<any>(
				this.getUrl('/radioreference/countries'),
				{ headers: this.getHeaders(), responseType: 'json' },
			));
			return res;
		} catch (error: any) {
			this.errorHandler(error);
			return { success: false, error: error.message };
		}
	}

	async rrGetStates(countryId: number): Promise<any> {
		try {
			const res = await firstValueFrom(this.ngHttpClient.get<any>(
				this.getUrl(`/radioreference/states?countryId=${countryId}`),
				{ headers: this.getHeaders(), responseType: 'json' },
			));
			return res;
		} catch (error: any) {
			this.errorHandler(error);
			return { success: false, error: error.message };
		}
	}

	async rrGetCounties(stateId: number): Promise<any> {
		try {
			const res = await firstValueFrom(this.ngHttpClient.get<any>(
				this.getUrl(`/radioreference/counties?stateId=${stateId}`),
				{ headers: this.getHeaders(), responseType: 'json' },
			));
			return res;
		} catch (error: any) {
			this.errorHandler(error);
			return { success: false, error: error.message };
		}
	}

	async rrGetSystems(countyId: number): Promise<any> {
		try {
			const res = await firstValueFrom(this.ngHttpClient.get<any>(
				this.getUrl(`/radioreference/systems?countyId=${countyId}`),
				{ headers: this.getHeaders(), responseType: 'json' },
			));
			return res;
		} catch (error: any) {
			this.errorHandler(error);
			return { success: false, error: error.message };
		}
	}

	// Alias methods for the talkgroup manager component
	async getRadioReferenceCountries(): Promise<any> {
		return this.rrGetCountries();
	}

	async getRadioReferenceStates(countryId: number): Promise<any> {
		return this.rrGetStates(countryId);
	}

	async getRadioReferenceCounties(stateId: number): Promise<any> {
		return this.rrGetCounties(stateId);
	}

	async getRadioReferenceSystems(countyId: number): Promise<any> {
		return this.rrGetSystems(countyId);
	}

	async getRadioReferenceTalkgroups(systemId: number): Promise<any> {
		try {
			const res = await firstValueFrom(this.ngHttpClient.get<any>(
				this.getUrl(`/radioreference/talkgroups?systemId=${systemId}`),
				{ headers: this.getHeaders(), responseType: 'json' },
			));
			return res;
		} catch (error: any) {
			this.errorHandler(error);
			return { success: false, error: error.message };
		}
	}

	async getRadioReferenceTalkgroupCategories(systemId: number): Promise<any> {
		try {
			const res = await firstValueFrom(this.ngHttpClient.get<any>(
				this.getUrl(`/radioreference/talkgroup-categories?systemId=${systemId}`),
				{ headers: this.getHeaders(), responseType: 'json' },
			));
			return res;
		} catch (error: any) {
			this.errorHandler(error);
			return { success: false, error: error.message };
		}
	}

	async getRadioReferenceTalkgroupsByCategory(systemId: number, categoryId: number, categoryName: string): Promise<any> {
		try {
			const res = await firstValueFrom(this.ngHttpClient.get<any>(
				this.getUrl(`/radioreference/talkgroups-by-category?systemId=${systemId}&categoryId=${categoryId}&categoryName=${encodeURIComponent(categoryName)}`),
				{ headers: this.getHeaders(), responseType: 'json' },
			));
			return res;
		} catch (error: any) {
			this.errorHandler(error);
			return { success: false, error: error.message };
		}
	}

	async getRadioReferenceSites(systemId: number): Promise<any> {
		try {
			const res = await firstValueFrom(this.ngHttpClient.get<any>(
				this.getUrl(`/radioreference/sites?systemId=${systemId}`),
				{ headers: this.getHeaders(), responseType: 'json' },
			));
			return res;
		} catch (error: any) {
			this.errorHandler(error);
			return { success: false, error: error.message };
		}
	}

	async rrImportToSystem(systemId: number, talkgroups: any[], sites: any[] = []): Promise<{ success: boolean, created?: number, updated?: number, error?: string }> {
		try {
			const res = await firstValueFrom(this.ngHttpClient.post<any>(
				this.getUrl('/radioreference/import-to-system'),
				{ systemId, talkgroups, sites },
				{ headers: this.getHeaders(), responseType: 'json' },
			));
			return res;
		} catch (error: any) {
			this.errorHandler(error);
			return { success: false, error: error.message };
		}
	}

	async reloadConfig(): Promise<any> {
		try {
			const res = await firstValueFrom(this.ngHttpClient.post<any>(
				this.getUrl('/config/reload'),
				{},
				{ headers: this.getHeaders(), responseType: 'json' },
			));
			return res;
		} catch (error: any) {
			this.errorHandler(error);
			return { success: false, error: error.message };
		}
	}

  async getAllUsers(): Promise<any> {
    try {
      const response = await firstValueFrom(this.ngHttpClient.get<any>(
        this.getUrl('/users'),
        { headers: this.getHeaders(), responseType: 'json' }
      ));
      return response;
    } catch (error: any) {
      console.error('Failed to get users:', error);
      throw error;
    }
  }

  async getAllGroups(): Promise<any> {
    try {
      const url = this.getUrl('/groups');
      
      const response = await firstValueFrom(
        this.ngHttpClient.get<any>(
          url,
          { headers: this.getHeaders(), responseType: 'json' }
        ).pipe(timeout(10000))
      );
      
      // The backend returns { groups: [...] }, so extract groups array
      if (response && response.groups) {
        return response.groups;
      } else if (Array.isArray(response)) {
        return response;
      } else {
        return [];
      }
    } catch (error: any) {
      console.error('Failed to get groups:', error);
      console.error('Error status:', error.status);
      console.error('Error message:', error.message);
      console.error('Error body:', error.error);
      throw error;
    }
  }

  async deleteUser(userId: number): Promise<any> {
    try {
      const response = await firstValueFrom(this.ngHttpClient.delete<any>(
        this.getUrl(`/users/${userId}`),
        { headers: this.getHeaders(), responseType: 'json' }
      ));
      return response;
    } catch (error: any) {
      console.error('Failed to delete user:', error);
      throw error;
    }
  }

  async bulkDeleteUsers(userIds: number[]): Promise<{ deleted: number[]; failed: { id: number; error: string }[] }> {
    const response = await firstValueFrom(this.ngHttpClient.post<{ deleted: number[]; failed: { id: number; error: string }[] }>(
      this.getUrl('/users/bulk-delete'),
      { userIds },
      { headers: this.getHeaders(), responseType: 'json' }
    ));
    return {
      deleted: response?.deleted || [],
      failed: response?.failed || [],
    };
  }

  async updateUser(userId: number, userData: any): Promise<any> {
    try {
      const response = await firstValueFrom(this.ngHttpClient.put<any>(
        this.getUrl(`/users/${userId}`),
        userData,
        { headers: this.getHeaders(), responseType: 'json' }
      ));
      return response;
    } catch (error: any) {
      console.error('Failed to update user:', error);
      throw error;
    }
  }

  async listPublicApiKeys(): Promise<any[]> {
    const response = await firstValueFrom(this.ngHttpClient.get<any>(
      this.getUrl('/public-api/keys'),
      { headers: this.getHeaders(), responseType: 'json' }
    ));
    return Array.isArray(response?.keys) ? response.keys : [];
  }

  async disablePublicApiKey(keyId: number): Promise<void> {
    await firstValueFrom(this.ngHttpClient.post<any>(
      this.getUrl(`/public-api/keys/${keyId}/disable`),
      {},
      { headers: this.getHeaders(), responseType: 'json' }
    ));
  }

  async setUserSuspended(userId: number, suspended: boolean): Promise<any> {
    const response = await firstValueFrom(this.ngHttpClient.post<any>(
      this.getUrl(`/users/${userId}/suspend`),
      { suspended },
      { headers: this.getHeaders(), responseType: 'json' }
    ));
    return response;
  }

  async syncStripeCustomers(): Promise<any> {
    try {
      const response = await firstValueFrom(this.ngHttpClient.post<any>(
        this.getUrl('/stripe-sync'),
        {},
        { headers: this.getHeaders(), responseType: 'json' }
      ));
      return response;
    } catch (error: any) {
      console.error('Failed to sync with Stripe:', error);
      throw error;
    }
  }

  async purgeData(type: 'calls' | 'logs', ids?: number[]): Promise<any> {
    try {
      const payload: any = { type };
      if (ids && ids.length > 0) {
        payload.ids = ids;
      }
      const response = await firstValueFrom(this.ngHttpClient.post<any>(
        this.getUrl(url.purge),
        payload,
        { headers: this.getHeaders(), responseType: 'json' }
      ));
      return response;
    } catch (error: any) {
      this.errorHandler(error);
      throw error;
    }
  }
}