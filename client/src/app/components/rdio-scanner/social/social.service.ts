/*
 * Copyright (C) 2026 Thinline Dynamic Solutions
 *
 * Licensed under the GNU GPL v3 (or later). See LICENSE.
 */

import { HttpClient, HttpHeaders } from '@angular/common/http';
import { Injectable } from '@angular/core';
import { Observable } from 'rxjs';

export interface SocialPost {
    id: number;
    incidentGroupId: number;
    destinationId: number;
    status: 'pending' | 'posted' | 'failed';
    auto: boolean;
    caption: string;
    externalPostId: string;
    permalink: string;
    error: string;
    postedBy: string;
    createdAt: number;
    postedAt: number;
}

/** A page an incident can be posted to, with the preview for one incident. */
export interface SocialTarget {
    id: number;
    platform: string;
    label: string;
    picture: string;
    /** The incident's system is routed to this page. */
    routed: boolean;
    caption: string;
    link: string;
    lastPost: SocialPost | null;
}

export interface SocialPostResult {
    destinationId: number;
    label: string;
    status: 'posted' | 'failed' | 'skipped';
    error?: string;
    post?: SocialPost;
}

export interface SocialDestination {
    id: number;
    platform: string;
    label: string;
    externalId: string;
    picture: string;
    systemIds: number[];
    enabled: boolean;
    autoPost: boolean;
    autoMinSeverity: 'high' | 'moderate' | 'low';
    autoDelayMinutes: number;
    autoSince: number;
    captionTemplate: string;
    createdAt: number;
    connected: boolean;
}

export interface SocialSettings {
    facebookAppId: string;
    facebookAppSecretSet: boolean;
    facebookRedirectUri: string;
    baseUrl: string;
    baseUrlFromRequest: boolean;
    incidentLinkExample: string;
    groupingEnabled: boolean;
}

export interface SocialAdminIncident {
    id: number;
    number: string;
    title: string;
    address: string;
    system: string;
    systemId: number;
    severity: string;
    kind: string;
    units: string[];
    startedAt: number;
    postedCount: number;
}

export interface SocialHistoryItem {
    post: SocialPost;
    incident?: { id: number; number: string; title: string; address: string; system: string; severity: string };
    destination?: { id: number; label: string; platform: string };
}

/**
 * Social posting API. Posting calls take the caller's auth headers: the admin
 * token in the admin console, or the listener's pin in the scanner.
 */
@Injectable({ providedIn: 'root' })
export class SocialPostingService {
    constructor(private http: HttpClient) {}

    targets(headers: HttpHeaders, incidentId: number): Observable<{ destinations: SocialTarget[]; posts: SocialPost[] }> {
        return this.http.get<{ destinations: SocialTarget[]; posts: SocialPost[] }>(
            `/api/social/destinations?incident=${incidentId}`, { headers });
    }

    graphic(headers: HttpHeaders, incidentId: number): Observable<Blob> {
        return this.http.get(`/api/social/graphic/${incidentId}.png`, { headers, responseType: 'blob' });
    }

    post(headers: HttpHeaders, body: { incidentId: number; destinationIds: number[]; captions?: Record<string, string>; force?: boolean }): Observable<{ results: SocialPostResult[] }> {
        return this.http.post<{ results: SocialPostResult[] }>('/api/social/post', body, { headers });
    }

    // ── Admin setup ──────────────────────────────────────────────────────

    settings(headers: HttpHeaders): Observable<SocialSettings> {
        return this.http.get<SocialSettings>('/api/admin/social/settings', { headers });
    }

    saveSettings(headers: HttpHeaders, body: { facebookAppId?: string; facebookAppSecret?: string }): Observable<SocialSettings> {
        return this.http.put<SocialSettings>('/api/admin/social/settings', body, { headers });
    }

    destinations(headers: HttpHeaders): Observable<{ destinations: SocialDestination[]; defaultCaption: string }> {
        return this.http.get<{ destinations: SocialDestination[]; defaultCaption: string }>('/api/admin/social/destinations', { headers });
    }

    saveDestination(headers: HttpHeaders, d: SocialDestination): Observable<SocialDestination> {
        return this.http.put<SocialDestination>(`/api/admin/social/destinations/${d.id}`, d, { headers });
    }

    removeDestination(headers: HttpHeaders, id: number): Observable<unknown> {
        return this.http.delete(`/api/admin/social/destinations/${id}`, { headers });
    }

    connectFacebook(headers: HttpHeaders): Observable<{ url: string }> {
        return this.http.post<{ url: string }>('/api/admin/social/facebook/connect', {}, { headers });
    }

    incidents(headers: HttpHeaders): Observable<{ incidents: SocialAdminIncident[] }> {
        return this.http.get<{ incidents: SocialAdminIncident[] }>('/api/admin/social/incidents', { headers });
    }

    history(headers: HttpHeaders, limit = 50): Observable<{ posts: SocialHistoryItem[] }> {
        return this.http.get<{ posts: SocialHistoryItem[] }>(`/api/admin/social/posts?limit=${limit}`, { headers });
    }
}

/** A readable message from an HTTP error. */
export function socialErrorText(err: any, fallback: string): string {
    const e = err?.error;
    if (typeof e === 'string' && e.trim()) {
        try {
            const parsed = JSON.parse(e);
            return parsed?.error || parsed?.message || e;
        } catch {
            return e;
        }
    }
    return e?.error || e?.message || fallback;
}
