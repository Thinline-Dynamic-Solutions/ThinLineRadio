/*
 * *****************************************************************************
 * Copyright (C) 2019-2024 Chrystian Huot <chrystian@huot.qc.ca>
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

import { Subscription } from "rxjs";

export interface RdioScannerAvoidOptions {
    all?: boolean;
    call?: RdioScannerCall;
    minutes?: number;
    status?: boolean;
    system?: RdioScannerSystem;
    talkgroup?: RdioScannerTalkgroup;
}

export interface RdioScannerAlerts {
    [key: string]: RdioScannerOscillatorData[];
}

export enum RdioScannerBeepStyle {
    Activate = 'activate',
    Deactivate = 'deactivate',
    Denied = 'denied',
}

export interface RdioScannerCall {
    audio?: {
        type: 'Buffer';
        data: number[];
    };
    audioName?: string;
    audioType?: string;
    dateTime: Date;
    delayed: boolean;
    frequencies?: RdioScannerCallFrequency[];
    frequency?: number;
    groupsData?: RdioScannerGroupData[];
    id: number;
    patches: number[];
    source?: number;
    sources?: RdioScannerCallSource[];
    system: number;
    tagData?: RdioScannerTagData;
    talkgroup: number;
    talkgroupData?: RdioScannerTalkgroup;
    systemData?: RdioScannerSystem;
    site?: number;
    siteData?: {
        id: number;
        label: string;
        siteRef: number;
        systemId: number;
    };
    /** Audio length in seconds from playback search; 0/missing means unknown. */
    duration?: number;
    hasTones?: boolean;
    toneSequence?: RdioScannerToneSequence;
    transcript?: string;
    transcriptConfidence?: number;
    transcriptionStatus?: string;
    transcriptAnnotations?: import('./transcript-utils').TranscriptAnnotation[];
}

export interface RdioScannerToneSequence {
    tones: RdioScannerTone[];
    matchedToneSet?: RdioScannerToneSet;
}

export interface RdioScannerTone {
    frequency: number;
    duration: number;
    type: 'a' | 'b' | 'long';
}

export interface RdioScannerToneSet {
    id: string;
    label: string;
    aTone?: RdioScannerToneSpec;
    bTone?: RdioScannerToneSpec;
    longTone?: RdioScannerToneSpec;
    tolerance?: number;
    minDuration?: number;
    geoCity?: string;
    geoLat?: number;
    geoLon?: number;
    geoRadiusMiles?: number;
    locationContext?: string;
    t911Location?: RdioScannerT911Place;
}

/** State/county/city that ThinLine 911 files a tone set under. */
export interface RdioScannerT911Place {
    state: string;
    county: string;
    city?: string;
}

export interface RdioScannerToneSpec {
    frequency: number;
    minDuration: number;
    maxDuration?: number;
}

export interface RdioScannerAlert {
    alertId: number;
    callId: number;
    systemId: number;
    talkgroupId: number;
    alertType: 'tone' | 'keyword' | 'tone+keyword' | 'transcript';
    toneDetected: boolean;
    keywordsMatched?: string; // JSON array
    transcriptSnippet?: string;
    transcript?: string;
    alertSummary?: string;
    transcriptionStatus?: string;
    transcriptAnnotations?: import('./transcript-utils').TranscriptAnnotation[];
    createdAt: number;
    systemLabel?: string;
    talkgroupLabel?: string;
    talkgroupName?: string;
    matchedToneSetName?: string; // Backward compatibility - first tone set
    matchedToneSetNames?: string[]; // All matched tone sets for stacked tones
    incidentLat?: number;
    incidentLon?: number;
    incidentAddress?: string;
    incidentNature?: string;
    incidentGeocodeStatus?: string;
}

/** Pushed when server-side incident mapping finishes for a call. */
export interface RdioScannerIncidentUpdate {
    callId: number;
    systemId: number;
    talkgroupId: number;
    incidentAddress?: string;
    incidentNature?: string;
    incidentLat?: number;
    incidentLon?: number;
    incidentGeocodeStatus?: string;
}

export interface RdioScannerTranscript {
    callId: number;
    systemId: number;
    talkgroupId: number;
    transcript: string;
    reviewedTranscript?: string;
    trainingReviewStatus?: string;
    transcriptionStatus?: string;
    timestamp?: number;
    alertSummary?: string;
    systemLabel?: string;
    talkgroupLabel?: string;
    talkgroupName?: string;
    transcriptAnnotations?: import('./transcript-utils').TranscriptAnnotation[];
}

export interface RdioScannerAlertPreference {
    userId: number;
    systemId?: number;        // Optional - used internally, not sent to API
    systemRef?: number;       // Used when sending to API (avoids ID collision)
    talkgroupId?: number;     // Optional - used internally, not sent to API
    talkgroupRef?: number;    // Used when sending to API (avoids ID collision)
    alertEnabled: boolean;
    toneAlerts: boolean;
    keywordAlerts: boolean;
    keywords: string[];
    keywordListIds: number[];
    toneSetIds?: string[];
    /** Per-channel notification sound override. Empty string = use global default. Filename format e.g. "alert.wav". */
    notificationSound?: string;
    /** Per-tone-set notification sound overrides. Key = toneSetId, value = filename e.g. "chirp_long.wav". */
    toneSetSounds?: { [toneSetId: string]: string };
    pagerAlert?: boolean;
    toneSetPagerAlerts?: { [toneSetId: string]: boolean };
}

export interface RdioScannerKeywordList {
    id: number;
    label: string;
    description?: string;
    keywords: string[];
    order: number;
    createdAt: number;
}

export interface RdioScannerCallFrequency {
    dbm?: number;
    errorCount?: number;
    freq?: number;
    len?: number;
    pos?: number;
    spikeCount?: number;
}

export interface RdioScannerCallSource {
    pos?: number;
    src?: number;
    tag?: string; // P25 talker alias / dynamic unit label
}

export interface RdioScannerCategory {
    label: string;
    status: RdioScannerCategoryStatus;
    type: RdioScannerCategoryType;
}

export enum RdioScannerCategoryStatus {
    Off = 'off',
    On = 'on',
    Partial = 'partial',
}

export enum RdioScannerCategoryType {
    Group = 'group',
    Tag = 'tag',
}

export interface RdioScannerConfig {
    alerts?: RdioScannerAlerts;
    branding?: string;
    email?: string;
    /** Reported by the server via the VER websocket message. CalVer YY.MM.NNN. */
    version?: string;
    groups: { [key: string]: { [key: number]: number[] } };
    groupsData: RdioScannerGroupData[];
    keypadBeeps: RdioScannerKeypadBeeps | undefined;
    options?: {
        userRegistrationEnabled?: boolean;
        stripePaywallEnabled?: boolean;
        emailServiceEnabled?: boolean;
        emailSmtpHost?: string;
        emailSmtpPort?: number;
        emailSmtpUsername?: string;
        emailSmtpPassword?: string;
        emailSmtpFromEmail?: string;
        emailSmtpFromName?: string;
        emailSmtpUseTLS?: boolean;
        emailLogoFilename?: string;
        emailLogoBorderRadius?: string;
        stripePublishableKey?: string;
        stripePriceId?: string;
        pricingOptions?: Array<{
            priceId: string;
            label: string;
            amount: string;
            trialDays?: number;
        }>;
        baseUrl?: string;
        /** Site-wide public scanner accent (#rrggbb). Users may override in Settings. */
        uiAccentColor?: string;
        turnstileEnabled?: boolean;
        turnstileSiteKey?: string;
        transcriptionEnabled?: boolean;
        /** When false, the console Map tab is hidden. */
        incidentMappingEnabled?: boolean;
        /** Incidents tab: calls grouped into incidents (needs incidentMappingEnabled). */
        incidentGroupingEnabled?: boolean;
        /** This user may post incidents to social destinations. */
        socialPosting?: boolean;
        /** Seconds to flash newly plotted pins; 0 disables. */
        newPinFlashSeconds?: number;
        /** Play a short sound when a pin is newly plotted. */
        newPinToneEnabled?: boolean;
        /** Alert sound id for new-plot tone. */
        newPinToneSound?: string;
        /** From the user's usergroup(s): default-on for newly scoped channels. */
        autoEnableNewTalkgroups?: boolean;
        /** Per-group feature gates (union across memberships / free groups). */
        features?: {
            liveFeed?: boolean;
            replay?: boolean;
            channels?: boolean;
            alerts?: boolean;
            transcripts?: boolean;
            stats?: boolean;
            map?: boolean;
            settings?: boolean;
            alertsSideRail?: boolean;
        };
        /** Anonymous free-group listening is active for this session. */
        freeListening?: boolean;
        /** Show upgrade CTA to public paid registration tiers. */
        upgradeAvailable?: boolean;
    };
    playbackGoesLive: boolean;
    showListenersCount: boolean;
    systems: RdioScannerSystem[];
    tags: { [key: string]: { [key: number]: number[] } };
    tagsData: RdioScannerTagData[];
    time12hFormat: boolean;
    timeZone?: string; // IANA zone of this instance; empty = browser zone
    userSettings?: { [key: string]: any }; // User-specific settings (tag colors, etc.)
    /** Server owner granted user-scoped public REST API access. */
    publicApiEnabled?: boolean;
    /** Admin lets this listener review and remove delayed calls. */
    delayModerator?: boolean;
    /** Admin console permissions granted by this listener's admin role. */
    adminPermissions?: string[];
    publicApiCapabilities?: {
        health?: boolean;
        transcripts?: boolean;
        alertWebhooks?: boolean;
        audio?: boolean;
    };
}

export interface RdioScannerIncidentGroup {
    id: number;
    number: string;
    systemId: number;
    systemLabel: string;
    title: string;
    severity: 'high' | 'moderate' | 'low' | string;
    kind: 'shots' | 'fire' | 'crash' | 'ems' | 'police' | string;
    side: 'police' | 'fire_ems' | string;
    status: 'active' | 'closed' | string;
    address: string;
    lat: number;
    lon: number;
    pinQuality: 'exact' | 'road' | 'approx' | '' | string;
    units: string[];
    dispatchCallId: number;
    dispatchTalkgroupId: number;
    /** Radio ids of the system and of every talkgroup its calls were on (dispatch first). */
    systemRef?: number;
    talkgroupRefs?: number[];
    dispatchTalkgroupLabel: string;
    dispatchTranscript: string;
    dispatchHasTones: boolean;
    startedAt: number;
    lastActivityAt: number;
    callCount: number;
    updateCount: number;
    activeUntil: number;
    distanceMiles?: number;
    /** Earlier incidents at the same address (feed only). */
    priorCount?: number;
}

export interface RdioScannerIncidentGroupEvent {
    event: 'created' | 'updated' | string;
    incident: RdioScannerIncidentGroup;
}

export interface RdioScannerEvent {
    alert?: any;
    incident?: RdioScannerIncidentUpdate;
    /** IGR push: an incident was created or changed. */
    incidentGroup?: RdioScannerIncidentGroupEvent;
    auth?: boolean;
    categories?: RdioScannerCategory[];
    call?: RdioScannerCall;
    config?: RdioScannerConfig;
    connectionLimit?: number;
    error?: string;
    expired?: boolean;
    holdSys?: boolean;
    holdTg?: boolean;
    linked?: boolean;
    listeners?: number;
    livefeedMode?: RdioScannerLivefeedMode;
    map?: RdioScannerLivefeedMap;
    pause?: boolean;
    playbackList?: RdioScannerPlaybackList;
    playbackPending?: number;
    queue?: number;
    time?: number;
    tooMany?: boolean;
}

export interface RdioScannerGroupData {
    id: number;
    alert?: string;
    label?: string;
    led?: string;
}

export interface RdioScannerKeypadBeeps {
    [RdioScannerBeepStyle.Activate]: RdioScannerOscillatorData[];
    [RdioScannerBeepStyle.Deactivate]: RdioScannerOscillatorData[];
    [RdioScannerBeepStyle.Denied]: RdioScannerOscillatorData[];
}

export interface RdioScannerLivefeed {
    active: boolean;
    minutes: number | undefined;
    timer: Subscription | undefined;
}

export interface RdioScannerLivefeedMap {
    [key: number]: {
        [key: number]: RdioScannerLivefeed;
    };
}

export enum RdioScannerLivefeedMode {
    Offline = 'offline',
    Online = 'online',
    Playback = 'playback',
}

export interface RdioScannerOscillatorData {
    begin: number;
    end: number;
    frequency: number;
    type: OscillatorType;
}

export interface RdioScannerPlaybackList {
    count: number;
    hasMore?: boolean;
    dateStart: Date;
    dateStop: Date;
    options: RdioScannerSearchOptions;
    results: RdioScannerCall[];
}

export interface RdioScannerSearchOptions {
    date?: Date;
    group?: string;
    limit: number;
    offset: number;
    sort: number;
    system?: number;
    tag?: string;
    talkgroup?: number;
    /** Multiple talkgroup refs (same system). Preferred when 2+ are selected. */
    talkgroups?: number[];
    unit?: number;
}

export interface RdioScannerSystem {
    id: number;
    /** Database primary key (server JSON field `systemId`). */
    systemId?: number;
    systemRef?: number;
    alert?: string;
    label: string;
    led?: 'blue' | 'cyan' | 'green' | 'magenta' | 'orange' | 'red' | 'white' | 'yellow';
    order?: number;
    talkgroups: RdioScannerTalkgroup[];
    type?: string;
    units: RdioScannerUnit[];
    alertsEnabled?: boolean;
}

export interface RdioScannerTagData {
    id: number;
    alert?: string;
    color?: string;
    label?: string;
    led?: string;
}

export interface RdioScannerTalkgroup {
    alert?: string;
    frequency?: number;
    groups: string[];
    /** Radio / trunked ID used on the air and in live feed maps (same as server `talkgroupRef`). */
    id: number;
    /** Database primary key from server JSON field `talkgroupId`; unique server-wide (unlike `id` ref). */
    talkgroupId?: number;
    talkgroupRef?: number;
    label: string;
    led?: 'blue' | 'cyan' | 'green' | 'magenta' | 'orange' | 'red' | 'white' | 'yellow';
    name: string;
    toneDetectionEnabled?: boolean;
    toneSets?: RdioScannerToneSet[];
    alertsEnabled?: boolean;
    tag: string;
    type?: string;
}

export interface RdioScannerUnit {
    id: number;
    label: string;
    unitRef: number;
    unitFrom: number;
    unitTo: number;
}

export { RdioScannerService } from './rdio-scanner.service';
