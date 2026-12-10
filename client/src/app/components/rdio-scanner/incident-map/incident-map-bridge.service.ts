/*
 * Copyright (C) 2025 Thinline Dynamic Solutions
 */

import { Injectable } from '@angular/core';
import { BehaviorSubject, Subject } from 'rxjs';
import { RdioScannerIncidentMapComponent } from './incident-map.component';

/** A request to show an incident on the Incidents tab: by incident id, or by one of its calls. */
export interface OpenIncidentRequest {
    incidentGroupId?: number;
    callId?: number;
}

/** Lets the docked scanner-column sidebar find the active map instance. */
@Injectable()
export class IncidentMapBridgeService {
    private readonly mapRef = new BehaviorSubject<RdioScannerIncidentMapComponent | null>(null);
    readonly map$ = this.mapRef.asObservable();
    private readonly refreshRef = new Subject<void>();
    readonly refresh$ = this.refreshRef.asObservable();

    register(map: RdioScannerIncidentMapComponent): void {
        this.mapRef.next(map);
        this.refreshRef.next();
    }

    unregister(map: RdioScannerIncidentMapComponent): void {
        if (this.mapRef.value === map) {
            this.mapRef.next(null);
            this.refreshRef.next();
        }
    }

    notifyChanged(): void {
        this.refreshRef.next();
    }

    getMap(): RdioScannerIncidentMapComponent | null {
        return this.mapRef.value;
    }

    // A map pin opens its incident. The console switches to the Incidents tab
    // and the incidents view, created lazily with the tab, takes the request.
    private readonly openIncidentRef = new Subject<OpenIncidentRequest>();
    readonly openIncident$ = this.openIncidentRef.asObservable();
    private pendingOpen: OpenIncidentRequest | null = null;

    requestOpenIncident(req: OpenIncidentRequest): void {
        this.pendingOpen = req;
        this.openIncidentRef.next(req);
    }

    /** The open request not yet handled, cleared on read. */
    takePendingIncident(): OpenIncidentRequest | null {
        const req = this.pendingOpen;
        this.pendingOpen = null;
        return req;
    }
}
