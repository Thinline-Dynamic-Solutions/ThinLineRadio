/*
 * Copyright (C) 2025 Thinline Dynamic Solutions
 */

import { HttpClient, HttpHeaders } from '@angular/common/http';
import { Injectable } from '@angular/core';
import { Observable } from 'rxjs';
import { RdioScannerIncidentGroup } from '../rdio-scanner';

/** One radio call on an incident's timeline. */
export interface IncidentGroupCall {
    callId: number;
    timestamp: number;
    talkgroupId: number;
    talkgroupLabel: string;
    hasTones: boolean;
    transcript: string;
    nature: string;
    address: string;
    units: string[];
    /** dispatch, address or unit: why the call joined. */
    joinedBy: string;
    isDispatch: boolean;
}

export interface IncidentGroupsMeta {
    activeMinutes: number;
    now: number;
}

export interface IncidentGroupDetail {
    incident: RdioScannerIncidentGroup;
    calls: IncidentGroupCall[];
    nearby: RdioScannerIncidentGroup[];
    /** Other incidents at the same address, newest first. */
    history: RdioScannerIncidentGroup[];
    meta: IncidentGroupsMeta;
}

/** Grouped incidents: GET /api/incident-groups and /api/incident-groups/{id}. */
@Injectable()
export class IncidentGroupsService {
    constructor(private http: HttpClient) {}

    private headers(pin?: string): HttpHeaders | undefined {
        return pin ? new HttpHeaders().set('Authorization', `Bearer ${pin}`) : undefined;
    }

    list(pin: string | undefined, since: number, limit = 200): Observable<{ incidents: RdioScannerIncidentGroup[]; meta: IncidentGroupsMeta }> {
        const url = `/api/incident-groups?since=${since}&limit=${limit}`;
        return this.http.get<{ incidents: RdioScannerIncidentGroup[]; meta: IncidentGroupsMeta }>(url, { headers: this.headers(pin) });
    }

    detail(pin: string | undefined, id: number): Observable<IncidentGroupDetail> {
        return this.http.get<IncidentGroupDetail>(`/api/incident-groups/${id}`, { headers: this.headers(pin) });
    }

    /** The incident a call belongs to. */
    byCall(pin: string | undefined, callId: number): Observable<{ id: number }> {
        return this.http.get<{ id: number }>(`/api/incident-groups/by-call/${callId}`, { headers: this.headers(pin) });
    }
}
