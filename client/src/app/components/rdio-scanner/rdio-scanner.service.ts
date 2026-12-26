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


import { EventEmitter, Inject, Injectable, NgZone, OnDestroy, DOCUMENT } from '@angular/core';
import { Router } from '@angular/router';
import { Subscription, timer } from 'rxjs';
import { takeWhile } from 'rxjs/operators';
import { AppUpdateService } from '../../shared/update/update.service';
import { PriorityPlayService } from './priority-play.service';
import { setInstanceTimeZone } from './instance-time';
import { clearListenLinkToken, listenLinkToken, withListenLink } from './listen-link';
import {
    RdioScannerAvoidOptions,
    RdioScannerBeepStyle,
    RdioScannerCall,
    RdioScannerCategory,
    RdioScannerCategoryStatus,
    RdioScannerCategoryType,
    RdioScannerConfig,
    RdioScannerEvent,
    RdioScannerLivefeed,
    RdioScannerLivefeedMap,
    RdioScannerLivefeedMode,
    RdioScannerOscillatorData,
    RdioScannerPlaybackList,
    RdioScannerSearchOptions,
} from './rdio-scanner';

declare global {
    interface Window {
        webkitAudioContext: typeof AudioContext;
    }
}

enum WebsocketCallFlag {
    Download = 'd',
    Play = 'p',
}

enum WebsocketCommand {
    Alert = 'ALT',
    Incident = 'INC',
    IncidentGroup = 'IGR',
    Call = 'CAL',
    Config = 'CFG',
    Error = 'ERR',
    Expired = 'XPR',
    ListCall = 'LCL',
    ListenersCount = 'LSC',
    LivefeedMap = 'LFM',
    Max = 'MAX',
    Pin = 'PIN',
    PinSet = 'PNS',
    Version = 'VER',
}

@Injectable()
export class RdioScannerService implements OnDestroy {
    static LOCAL_STORAGE_KEY_LEGACY = 'rdio-scanner';
    static LOCAL_STORAGE_KEY_LFM = 'rdio-scanner-lfm';
    static LOCAL_STORAGE_KEY_PIN = 'rdio-scanner-pin';
    static LOCAL_STORAGE_KEY_HOLD_SYS = 'rdio-scanner-hold-sys';
    static LOCAL_STORAGE_KEY_HOLD_TG = 'rdio-scanner-hold-tg';
    static LOCAL_STORAGE_KEY_HIDDEN_SYSTEMS = 'rdio-scanner-hidden-systems';

    event = new EventEmitter<RdioScannerEvent>();

    /** Web Audio, decode callbacks, and RxJS timers often run outside Angular's zone; without this, Now Playing can lag ~500ms behind audio. */
    private emitEvent(payload: RdioScannerEvent): void {
        this.ngZone.run(() => this.event.emit(payload));
    }

    private pinExpired: boolean = false;

    private audioContext: AudioContext | undefined;

    private audioSource: AudioBufferSourceNode | undefined;
    private audioGainNode: GainNode | undefined;
    private audioSourceStartTime = NaN;
    private volume = 1.0; // Volume level (0.0 to 1.0)

    private call: RdioScannerCall | undefined;
    private callPrevious: RdioScannerCall | undefined;
    private callQueue: RdioScannerCall[] = [];

    private categories: RdioScannerCategory[] = [];

    private config: RdioScannerConfig = {
        groups: {},
        groupsData: [],
        keypadBeeps: undefined,
        playbackGoesLive: false,
        showListenersCount: false,
        systems: [],
        tags: {},
        tagsData: [],
        time12hFormat: false,
    };

    getConfig(): RdioScannerConfig {
        return this.config;
    }

    /** Current category list (same reference as live updates). */
    getCategories(): RdioScannerCategory[] {
        return this.categories;
    }

    /** Current livefeed enable map (same reference as live updates). */
    getLivefeedMap(): RdioScannerLivefeedMap {
        return this.livefeedMap;
    }

    /** The talkgroups the listener turned on, ignoring a temporary Hold System / Hold TG. */
    getSelectedLivefeedMap(): RdioScannerLivefeedMap {
        return this.livefeedMapPriorToHoldSystem || this.livefeedMapPriorToHoldTalkgroup || this.livefeedMap;
    }

    private instanceId = 'default';

    private livefeedMap = {} as RdioScannerLivefeedMap;
    private livefeedMapPriorToHoldSystem: RdioScannerLivefeedMap | undefined;
    private livefeedMapPriorToHoldTalkgroup: RdioScannerLivefeedMap | undefined;
    /** Keys (`sysId:tgId`) from the last CFG rebuild; used to detect newly scoped channels. */
    private previousScopedLivefeedKeys = new Set<string>();
    private hasScopedLivefeedBaseline = false;
    private livefeedMode = RdioScannerLivefeedMode.Offline;
    private livefeedModePriorToPlayback: RdioScannerLivefeedMode | undefined;
    private livefeedPaused = false;

    private oscillatorContext: AudioContext | undefined;

    private playbackList: RdioScannerPlaybackList | undefined;
    private playbackPending: number | undefined;
    private playbackRefreshing = false;
    private isOneOffPlayback = false; // Track if this is a one-off playback (e.g., from alerts) vs playback list

    private skipDelay: Subscription | undefined;

    private websocket: WebSocket | undefined;
    private linked = false;
    private isReconnecting = false;
    private reconnectAttempts = 0;
    private reconnectDelay = 2000; // Start with 2 seconds
    private configReceived = false;
    /** True while the server is waiting for PIN auth — CFG will not arrive yet. */
    private awaitingPinAuth = false;
    private configWatchdogTimer: ReturnType<typeof setTimeout> | null = null;
    private configRetryTimer: ReturnType<typeof setTimeout> | null = null;

    // Audio encryption — key obtained from relay server via ECDH, held in memory only.
    private audioDecryptionKey: CryptoKey | undefined;

    constructor(
        appUpdateService: AppUpdateService,
        private router: Router,
        private ngZone: NgZone,
        @Inject(DOCUMENT) private document: Document,
        private priorityPlayService: PriorityPlayService,
    ) {
        if (router.url.endsWith('/reset')) {
            window?.localStorage?.clear();

            router.navigateByUrl(router.url.replace('/reset', ''), {
                replaceUrl: true,
            }).then(() => window?.location?.reload());

            return;
        }

        this.bootstrapAudio();

        this.initializeInstanceId();

        this.readLivefeedMap();

        this.loadHoldStates();

        this.connectWhenReady();
    }

    /** Wait for server config load after restart, then open the websocket. */
    private connectWhenReady(attemptsLeft = 60): void {
        fetch('/api/ready', { cache: 'no-store' })
            .then((res) => res.json().then((body: { ready?: boolean }) => ({ ok: res.ok, body })))
            .then(({ ok, body }) => {
                if (ok && body?.ready) {
                    this.openWebsocket();
                    return;
                }
                if (attemptsLeft > 0) {
                    setTimeout(() => this.connectWhenReady(attemptsLeft - 1), 500);
                } else {
                    this.openWebsocket();
                }
            })
            .catch(() => {
                if (attemptsLeft > 0) {
                    setTimeout(() => this.connectWhenReady(attemptsLeft - 1), 500);
                } else {
                    this.openWebsocket();
                }
            });
    }

    authenticate(password: string): void {
        // Don't send PIN if it's expired (prevents authentication loop)
        if (this.pinExpired) {
            return;
        }
        this.awaitingPinAuth = false;
        this.sendtoWebsocket(WebsocketCommand.Pin, window.btoa(password));
        // After submitting a PIN, CFG should arrive — watch for it again.
        this.armConfigWatchdog();
    }

    avoid(options: RdioScannerAvoidOptions = {}): void {
        const clearTimer = (lfm: RdioScannerLivefeed): void => {
            lfm.minutes = undefined;
            lfm.timer?.unsubscribe();
            lfm.timer = undefined;
        };

        const setTimer = (lfm: RdioScannerLivefeed, minutes: number): void => {
            lfm.minutes = minutes;
            lfm.timer = timer(minutes * 60 * 1000).subscribe(() => {
                lfm.active = true;
                lfm.minutes = undefined;
                lfm.timer = undefined;

                this.rebuildCategories();
                this.saveLivefeedMap();

                this.emitEvent({
                    categories: this.categories,
                    map: this.livefeedMap,
                });
            });
        };

        if (this.livefeedMapPriorToHoldSystem) {
            this.livefeedMapPriorToHoldSystem = undefined;
        }

        if (this.livefeedMapPriorToHoldTalkgroup) {
            this.livefeedMapPriorToHoldTalkgroup = undefined;
        }

        // Save cleared hold states to local storage
        this.saveHoldStates();

        if (typeof options.all === 'boolean') {
            Object.keys(this.livefeedMap).map((sys: string) => +sys).forEach((sys: number) => {
                Object.keys(this.livefeedMap[sys]).map((tg: string) => +tg).forEach((tg: number) => {
                    const lfm = this.livefeedMap[sys][tg];
                    clearTimer(lfm);
                    lfm.active = typeof options.status === 'boolean' ? options.status : !!options.all;
                });
            });

        } else if (options.call) {
            const lfm = this.livefeedMap[options.call.system][options.call.talkgroup];
            clearTimer(lfm);
            lfm.active = typeof options.status === 'boolean' ? options.status : !lfm.active;
            if (typeof options.minutes === 'number') setTimer(lfm, options.minutes);

        } else if (options.system && options.talkgroup) {
            const lfm = this.livefeedMap[options.system.id][options.talkgroup.id];
            clearTimer(lfm);
            lfm.active = typeof options.status === 'boolean' ? options.status : !lfm.active;
            if (typeof options.minutes === 'number') setTimer(lfm, options.minutes);

        } else if (options.system && !options.talkgroup) {
            const sys = options.system.id;
            Object.keys(this.livefeedMap[sys]).map((tg: string) => +tg).forEach((tg: number) => {
                const lfm = this.livefeedMap[sys][tg];
                clearTimer(lfm);
                lfm.active = typeof options.status === 'boolean' ? options.status : !lfm.active;
            });

        } else {
            const call = this.call || this.callPrevious;
            if (call) {
                const lfm = this.livefeedMap[call.system][call.talkgroup];
                clearTimer(lfm);
                lfm.active = typeof options.status === 'boolean' ? options.status : !lfm.active;
                if (typeof options.minutes === 'number') setTimer(lfm, options.minutes);
            }
        }

        if (this.livefeedMode !== RdioScannerLivefeedMode.Playback) {
            this.cleanQueue();
        }

        this.rebuildCategories();

        this.saveLivefeedMap();

        if (this.livefeedMode === RdioScannerLivefeedMode.Online) {
            this.startLivefeed();
        }

        this.emitEvent({
            categories: this.categories,
            holdSys: false,
            holdTg: false,
            map: this.livefeedMap,
            queue: this.callQueue.length,
        });
    }

    /**
     * Set the live-feed `active` state for an explicit set of channels in one batch.
     *
     * This is the bulk-toggle entry point used by the Scan Lists UI: it mirrors the
     * mobile app's `_toggleAllInList` behavior — flip exactly the channels we were
     * given, leave every other talkgroup's livefeed state untouched. That makes the
     * scan-list checkbox additive (combines with manual Channels-tab selections)
     * instead of overriding the entire map.
     */
    setLivefeedActiveForChannels(
        refs: { systemId: string | number; talkgroupId: string | number }[],
        active: boolean,
    ): void {
        if (!this.config?.systems?.length || !refs.length) {
            return;
        }

        const validSystemIds = new Set(this.config.systems.map((s) => s.id));
        let changed = false;

        for (const ref of refs) {
            const sysId = typeof ref.systemId === 'number' ? ref.systemId : parseInt(ref.systemId, 10);
            const tgId = typeof ref.talkgroupId === 'number' ? ref.talkgroupId : parseInt(ref.talkgroupId, 10);
            if (Number.isNaN(sysId) || Number.isNaN(tgId)) continue;
            if (!validSystemIds.has(sysId)) continue;

            if (!this.livefeedMap[sysId]) {
                this.livefeedMap[sysId] = {};
            }
            if (!this.livefeedMap[sysId][tgId]) {
                this.livefeedMap[sysId][tgId] = {} as RdioScannerLivefeed;
            }
            if (this.livefeedMap[sysId][tgId].active !== active) {
                this.livefeedMap[sysId][tgId].active = active;
                changed = true;
            }
        }

        if (!changed) {
            return;
        }

        this.rebuildCategories();
        this.saveLivefeedMap();

        this.emitEvent({
            categories: this.categories,
            map: this.livefeedMap,
        });

        if (this.livefeedMode === RdioScannerLivefeedMode.Online) {
            this.startLivefeed();
        }
    }

    async beep(style = RdioScannerBeepStyle.Activate): Promise<void> {
        const seq = this.config.keypadBeeps && this.config.keypadBeeps[style];

        if (seq) await this.playOscillatorSequence(seq);
    }

    clearPin(): void {
        window?.localStorage.removeItem(RdioScannerService.LOCAL_STORAGE_KEY_PIN);
        this.savePublicApiEnabled(false);
    }

    disconnect(): void {
        // Reset reconnection flags to prevent automatic reconnection
        this.isReconnecting = false;
        this.reconnectAttempts = 0;
        // Close the WebSocket with code 1000 (clean close) to prevent reconnection
        this.closeWebsocket();
        // Also clear PIN and reset state
        this.clearPin();
        this.linked = false;
        this.pinExpired = false;
    }

    clearHoldStates(): void {
        window?.localStorage.removeItem(RdioScannerService.LOCAL_STORAGE_KEY_HOLD_SYS);
        window?.localStorage.removeItem(RdioScannerService.LOCAL_STORAGE_KEY_HOLD_TG);
        this.pendingHoldSys = false;
        this.pendingHoldTg = false;
    }

    private saveHoldStates(): void {
        if (this.livefeedMapPriorToHoldSystem) {
            window?.localStorage?.setItem(RdioScannerService.LOCAL_STORAGE_KEY_HOLD_SYS, 'true');
        } else {
            window?.localStorage?.removeItem(RdioScannerService.LOCAL_STORAGE_KEY_HOLD_SYS);
        }

        if (this.livefeedMapPriorToHoldTalkgroup) {
            window?.localStorage?.setItem(RdioScannerService.LOCAL_STORAGE_KEY_HOLD_TG, 'true');
        } else {
            window?.localStorage?.removeItem(RdioScannerService.LOCAL_STORAGE_KEY_HOLD_TG);
        }
    }

    private loadHoldStates(): void {
        const holdSys = window?.localStorage?.getItem(RdioScannerService.LOCAL_STORAGE_KEY_HOLD_SYS) === 'true';
        const holdTg = window?.localStorage?.getItem(RdioScannerService.LOCAL_STORAGE_KEY_HOLD_TG) === 'true';

        // If we have hold states saved, we need to restore them when the livefeed map is available
        if (holdSys || holdTg) {
            // Store the flags to restore later when we have a call and livefeed map
            this.pendingHoldSys = holdSys;
            this.pendingHoldTg = holdTg;
        }
    }

    private pendingHoldSys = false;
    private pendingHoldTg = false;

    holdSystem(options?: { resubscribe?: boolean }): void {
        if (!this.livefeedMap) {
            return;
        }

        const call = this.call || this.callPrevious;
        const releasing = !!this.livefeedMapPriorToHoldSystem;

        // Match mobile: release does not need a playing call; activate does.
        if (!releasing && !call) {
            return;
        }

        if (releasing) {
            this.livefeedMap = this.livefeedMapPriorToHoldSystem!;
            this.livefeedMapPriorToHoldSystem = undefined;
        } else {
            if (this.livefeedMapPriorToHoldTalkgroup) {
                this.holdTalkgroup({ resubscribe: false });
            }

            this.livefeedMapPriorToHoldSystem = this.livefeedMap;

            this.livefeedMap = Object.keys(this.livefeedMap).map((sys) => +sys).reduce((sysMap, sys) => {
                const allOn = Object.keys(this.livefeedMap[sys]).map((tg) => +tg).every((tg) => !this.livefeedMap[sys][tg]);

                sysMap[sys] = Object.keys(this.livefeedMap[sys]).map((tg) => +tg).reduce((tgMap, tg) => {
                    this.livefeedMap[sys][tg].timer?.unsubscribe();

                    tgMap[tg] = {
                        active: sys === call!.system ? allOn || this.livefeedMap[sys][tg].active : false,
                    } as RdioScannerLivefeed;

                    return tgMap;
                }, {} as { [key: number]: RdioScannerLivefeed });

                return sysMap;
            }, {} as RdioScannerLivefeedMap);

            this.cleanQueue();
        }

        this.rebuildCategories();

        if (typeof options?.resubscribe !== 'boolean' || options.resubscribe) {
            if (this.livefeedMode === RdioScannerLivefeedMode.Online) {
                this.startLivefeed();
            }
        }

        this.emitEvent({
            categories: this.categories,
            holdSys: !!this.livefeedMapPriorToHoldSystem,
            holdTg: false,
            map: this.livefeedMap,
            queue: this.callQueue.length,
        });

        this.saveHoldStates();
    }

    holdTalkgroup(options?: { resubscribe?: boolean }): void {
        if (!this.livefeedMap) {
            return;
        }

        const call = this.call || this.callPrevious;
        const releasing = !!this.livefeedMapPriorToHoldTalkgroup;

        if (!releasing && !call) {
            return;
        }

        if (releasing) {
            this.livefeedMap = this.livefeedMapPriorToHoldTalkgroup!;
            this.livefeedMapPriorToHoldTalkgroup = undefined;
        } else {
            if (this.livefeedMapPriorToHoldSystem) {
                this.holdSystem({ resubscribe: false });
            }

            this.livefeedMapPriorToHoldTalkgroup = this.livefeedMap;

            this.livefeedMap = Object.keys(this.livefeedMap).map((sys) => +sys).reduce((sysMap, sys) => {
                sysMap[sys] = Object.keys(this.livefeedMap[sys]).map((tg) => +tg).reduce((tgMap, tg) => {
                    this.livefeedMap[sys][tg].timer?.unsubscribe();

                    tgMap[tg] = {
                        active: sys === call!.system ? tg === call!.talkgroup : false,
                    } as RdioScannerLivefeed;

                    return tgMap;
                }, {} as { [key: number]: RdioScannerLivefeed });

                return sysMap;
            }, {} as RdioScannerLivefeedMap);

            this.cleanQueue();
        }

        this.rebuildCategories();

        if (typeof options?.resubscribe !== 'boolean' || options.resubscribe) {
            if (this.livefeedMode === RdioScannerLivefeedMode.Online) {
                this.startLivefeed();
            }
        }

        this.emitEvent({
            categories: this.categories,
            holdSys: false,
            holdTg: !!this.livefeedMapPriorToHoldTalkgroup,
            map: this.livefeedMap,
            queue: this.callQueue.length,
        });

        this.saveHoldStates();
    }

    isAvoided(call: RdioScannerCall): boolean {
        return !!this.livefeedMap[call.system] && this.livefeedMap[call.system][call.talkgroup]?.active !== true;
    }

    isAvoidedTimer(call: RdioScannerCall): number {
        if (!!this.livefeedMap[call.system] && this.livefeedMap[call.system][call.talkgroup]?.minutes !== undefined) {
            return this.livefeedMap[call.system][call.talkgroup]?.minutes || 0;
        }
        return 0;
    }

    isPatched(call: RdioScannerCall): boolean {
        return this.isAvoided(call) && call.patches?.some((tg) => {
            return !!this.livefeedMap[call.system] && this.livefeedMap[call.system][tg]?.active || false;
        });
    }

    livefeed(): void {
        if (this.livefeedMode === RdioScannerLivefeedMode.Offline) {
            this.startLivefeed();

        } else if (this.livefeedMode === RdioScannerLivefeedMode.Online) {
            this.stopLivefeed();

        } else if (this.livefeedMode === RdioScannerLivefeedMode.Playback) {
            this.stopPlaybackMode();
        }
    }

    loadAndDownload(id: number): void {
        if (!id) {
            return;
        }

        this.getCall(id, WebsocketCallFlag.Download);
    }

    loadAndPlay(id: number, options?: { preserveQueue?: boolean }): void {
        if (!id) {
            return;
        }

        if (this.skipDelay) {
            this.skipDelay.unsubscribe();

            this.skipDelay = undefined;
        }

        this.playbackPending = id;

        this.stop();

        // Mark as one-off playback if we don't have a playbackList
        // This prevents auto-advancing through old search results when playing from alerts
        this.isOneOffPlayback = !this.playbackList;

        const clearQueueOnPlay = this.isOneOffPlayback && !options?.preserveQueue;

        // Clear the call queue when playing a one-off call to prevent queued calls from playing
        // This is especially important when coming from the playback screen where calls may be queued.
        // Live-feed history replay passes preserveQueue so backed-up calls are kept.
        if (clearQueueOnPlay) {
            this.clearQueue();
            this.emitEvent({ queue: 0 });
        }

        const queueEventValue = clearQueueOnPlay ? 0 : undefined;
        
        if (this.livefeedMode === RdioScannerLivefeedMode.Offline) {
            // Store previous mode before entering playback (should be Offline in this case)
            this.livefeedModePriorToPlayback = this.livefeedMode;
            this.livefeedMode = RdioScannerLivefeedMode.Playback;
            // Clear any existing playbackList when switching to playback mode for a one-off call
            if (this.isOneOffPlayback) {
                this.playbackList = undefined;
            }

            if (this.livefeedMapPriorToHoldSystem) {
                this.holdSystem({ resubscribe: false });
            }

            if (this.livefeedMapPriorToHoldTalkgroup) {
                this.holdTalkgroup({ resubscribe: false });
            }

            this.emitEvent({ livefeedMode: this.livefeedMode, playbackPending: id, queue: queueEventValue });
        } else if (this.livefeedMode === RdioScannerLivefeedMode.Online) {
            if (this.isOneOffPlayback) {
                // One-off archive play (e.g. alerts) while live feed is on — keep streaming.
                this.playbackList = undefined;
                this.emitEvent({ livefeedMode: this.livefeedMode, playbackPending: id, queue: queueEventValue });
            } else {
                // Search playback: enter Playback mode so skip/auto-advance walks the result list.
                // Do not call stopLivefeed(). That sets Offline, and queue() drops the call
                // that comes back, so the first play does nothing and the feed shows off.
                this.livefeedModePriorToPlayback = this.livefeedMode;
                this.livefeedMode = RdioScannerLivefeedMode.Playback;
                this.clearQueue();
                this.sendtoWebsocket(WebsocketCommand.LivefeedMap, null);
                this.emitEvent({ livefeedMode: this.livefeedMode, playbackPending: id, queue: 0 });
            }

        } else if (this.livefeedMode === RdioScannerLivefeedMode.Playback) {
            // If we're already in playback mode but don't have a playbackList, 
            // this is likely a one-off call - clear any stale playbackList
            if (this.isOneOffPlayback) {
                this.playbackList = undefined;
            }
            this.emitEvent({ playbackPending: id, queue: queueEventValue });
        }

        this.getCall(id, WebsocketCallFlag.Play);
    }

    ngOnDestroy(): void {
        this.isReconnecting = false; // Stop reconnection attempts
        this.closeWebsocket();

        this.stop();
    }

    pause(status = !this.livefeedPaused): void {
        this.livefeedPaused = status;

        if (status) {
            this.audioContext?.suspend();

        } else {
            this.audioContext?.resume();

            this.play();
        }

        this.emitEvent({ pause: this.livefeedPaused });
    }

    async play(call?: RdioScannerCall | undefined): Promise<void> {
        if (this.livefeedPaused || this.skipDelay) {
            return;

        } else if (call?.audio) {
            if (this.call) {
                this.stop({ emit: false });
            }

            this.call = call;

        } else if (this.call) {
            return;

        } else {
            this.call = this.callQueue.shift();
        }

        if (!this.call?.audio) {
            return;
        }

        const queue = this.livefeedMode === RdioScannerLivefeedMode.Playback
            ? this.getPlaybackQueueCount()
            : this.callQueue.length;

        // Emit the call immediately so Now Playing updates as soon as the call is
        // dequeued — before decoding starts. This eliminates the blank gap between
        // transmissions caused by the async decode + skipDelay timer.
        this.emitEvent({ call: this.call, queue });

        // If the audio is encrypted, decrypt it first before building the ArrayBuffer.
        let audioBytes: Uint8Array;
        if (this.call.audioType === 'EncryptedAES256GCM' && typeof this.call.audio?.data === 'string') {
            const decrypted = await this.decryptAudio(this.call.audio.data);
            if (!decrypted) {
                this.skip({ delay: false });
                return;
            }
            audioBytes = decrypted;
        } else {
            audioBytes = new Uint8Array(this.call.audio.data.length);
            for (let i = 0; i < this.call.audio.data.length; i++) {
                audioBytes[i] = this.call.audio.data[i];
            }
        }

        const arrayBuffer = audioBytes.buffer.slice(audioBytes.byteOffset, audioBytes.byteOffset + audioBytes.byteLength);

        this.audioContext?.decodeAudioData(arrayBuffer as ArrayBuffer, async (buffer) => {
            if (!this.audioContext || this.audioSource || !this.call) {
                return;
            }

            await this.playAlert(this.call);

            this.audioSource = this.audioContext.createBufferSource();
            this.audioSource.buffer = buffer;
            
            // Create gain node for volume control if it doesn't exist
            if (!this.audioGainNode) {
                this.audioGainNode = this.audioContext.createGain();
                this.audioGainNode.gain.value = this.volume;
                this.audioGainNode.connect(this.audioContext.destination);
            }
            
            this.audioSource.connect(this.audioGainNode);
            this.audioSource.onended = () => this.skip({ delay: true });
            this.audioSource.start();

            timer(0, 500).pipe(takeWhile(() => !!this.call)).subscribe(() => {
                if (this.audioContext && !isNaN(this.audioContext.currentTime)) {
                    if (isNaN(this.audioSourceStartTime)) {
                        this.audioSourceStartTime = this.audioContext.currentTime;
                    }

                    if (!this.livefeedPaused) {
                        this.emitEvent({ time: this.audioContext.currentTime - this.audioSourceStartTime });
                    }
                }
            });
        }, () => {
            this.skip({ delay: false });
        });
    }

    queue(call: RdioScannerCall, options?: { priority?: boolean }): void {
        if (!call?.audio || this.livefeedMode === RdioScannerLivefeedMode.Offline) {
            return;
        }

        // Archive / "play now" jumps the queue. Live priority levels: 0 off,
        // 1 Std, 2 P1, 3 P2, 4 P3. Higher numbers sort ahead of lower ones.
        const incomingLevel = options?.priority
            ? 99
            : this.priorityPlayService.getLevel(call.system, call.talkgroup);

        if (options?.priority) {
            this.callQueue.unshift(call);

        } else if (incomingLevel > 0) {
            // Higher priority first; within the same level keep air time order so
            // reconnect/past intake does not play out of sequence.
            const incomingTs = this.callAirTimeMs(call);
            const insertAt = this.callQueue.findIndex((queued) => {
                const queuedLevel = this.priorityPlayService.getLevel(queued.system, queued.talkgroup);
                if (queuedLevel < incomingLevel) {
                    return true;
                }
                if (queuedLevel > incomingLevel || incomingTs == null) {
                    return false;
                }
                const queuedTs = this.callAirTimeMs(queued);
                return queuedTs != null && queuedTs > incomingTs;
            });
            if (insertAt === -1) {
                this.callQueue.push(call);
            } else {
                this.callQueue.splice(insertAt, 0, call);
            }
        } else {
            const incomingTs = this.callAirTimeMs(call);
            if (incomingTs == null) {
                this.callQueue.push(call);
            } else {
                const insertAt = this.callQueue.findIndex((queued) => {
                    const queuedTs = this.callAirTimeMs(queued);
                    return queuedTs != null && queuedTs > incomingTs;
                });
                if (insertAt === -1) {
                    this.callQueue.push(call);
                } else {
                    this.callQueue.splice(insertAt, 0, call);
                }
            }
        }

        // P1+ cuts a lower-priority call already playing; the interrupted call
        // goes back on the queue to finish after (#391). The console moves it
        // into Recent when play() emits the higher-priority call (#392).
        const playing = this.call;
        if (
            playing &&
            !this.livefeedPaused &&
            this.livefeedMode === RdioScannerLivefeedMode.Online &&
            incomingLevel >= 2
        ) {
            const playingLevel = this.priorityPlayService.getLevel(playing.system, playing.talkgroup);
            if (incomingLevel > playingLevel) {
                this.callQueue = this.callQueue.filter((c) => c !== call && c !== playing);
                this.callQueue.unshift(playing);
                this.callQueue.unshift(call);
                this.preemptPlayingCall();
                return;
            }
        }

        if (this.audioSource || this.call || this.livefeedPaused || this.skipDelay) {
            this.emitEvent({
                queue: this.livefeedMode === RdioScannerLivefeedMode.Online ? this.callQueue.length : this.getPlaybackQueueCount(),
            });

        } else {
            this.play();
        }
    }

    /**
     * Stop the current call's audio without emitting, then play the front of
     * the queue. Leaving the console's `call` set until play() emits the next
     * one puts the interrupted transmission in Recent history.
     */
    private preemptPlayingCall(): void {
        if (this.skipDelay) {
            this.skipDelay.unsubscribe();
            this.skipDelay = undefined;
        }
        if (this.audioSource) {
            this.audioSource.onended = null;
            try {
                this.audioSource.stop();
            } catch {
                // already stopped
            }
            this.audioSource.disconnect();
            this.audioSource = undefined;
            this.audioSourceStartTime = NaN;
        }
        if (this.call) {
            this.callPrevious = this.call;
            this.call = undefined;
        }
        this.play();
    }

    replay(): void {
        this.play(this.call || this.callPrevious);
    }

    static LOCAL_STORAGE_KEY_IS_SYSTEM_ADMIN = 'rdio-scanner-is-system-admin';
    static LOCAL_STORAGE_KEY_PUBLIC_API_ENABLED = 'rdio-scanner-public-api-enabled';

    isSystemAdmin(): boolean {
        return window?.localStorage?.getItem(RdioScannerService.LOCAL_STORAGE_KEY_IS_SYSTEM_ADMIN) === 'true';
    }

    /** System admins, or listeners whose admin role grants the permission. */
    hasAdminPermission(permission: string): boolean {
        return this.isSystemAdmin() || !!this.config?.adminPermissions?.includes(permission);
    }

    /** System admins and admin role holders may open the admin console. */
    hasAdminAccess(): boolean {
        return this.isSystemAdmin() || !!this.config?.adminPermissions?.length;
    }

    saveIsSystemAdmin(value: boolean): void {
        window?.localStorage?.setItem(RdioScannerService.LOCAL_STORAGE_KEY_IS_SYSTEM_ADMIN, String(value));
    }

    isPublicApiEnabled(): boolean {
        return window?.localStorage?.getItem(RdioScannerService.LOCAL_STORAGE_KEY_PUBLIC_API_ENABLED) === 'true';
    }

    savePublicApiEnabled(value: boolean): void {
        window?.localStorage?.setItem(RdioScannerService.LOCAL_STORAGE_KEY_PUBLIC_API_ENABLED, String(!!value));
    }

    /** A share-link tab shows only what the link allows, even when this browser is signed in. */
    readPin(): string | undefined {
        if (listenLinkToken()) {
            return undefined;
        }
        const pin = window?.localStorage?.getItem(RdioScannerService.LOCAL_STORAGE_KEY_PIN);

        return pin ? window.atob(pin) : undefined;
    }

    /** Signing in leaves the share link so the account's own access applies. */
    savePin(pin: string): void {
        clearListenLinkToken();
        window?.localStorage?.setItem(RdioScannerService.LOCAL_STORAGE_KEY_PIN, window.btoa(pin));
    }

    searchCalls(options: RdioScannerSearchOptions): void {
        this.sendtoWebsocket(WebsocketCommand.ListCall, options);
    }

    skip(options?: { delay?: boolean }): void {
        const play = () => {
            if (this.livefeedMode === RdioScannerLivefeedMode.Playback) {
                // Only auto-advance if we have a playback list AND this is not a one-off playback
                // If no playback list or it's a one-off playback (e.g., from alerts) - stop playback mode
                if (this.playbackList && !this.isOneOffPlayback) {
                    this.playbackNextCall();
                } else {
                    // One-off playback finished - exit playback mode and reset flag
                    this.isOneOffPlayback = false;
                    this.stopPlaybackMode();
                }

            } else {
                this.play();
            }
        };

        if (options?.delay) {
            // Natural end: emit stop so the UI moves the call into history and clears
            // Now Playing immediately. Previously we used emit:false to avoid a blank
            // row between calls, but that left history and metadata out of sync until
            // the next call decoded (timer + decode latency).
            this.stop({ emit: true });

            this.skipDelay = timer(350).subscribe(() => {
                this.skipDelay = undefined;

                play();
            });

        } else {
            // Immediate skip (user action or decode error) — clear the display now.
            this.stop();

            if (this.skipDelay) {
                this.skipDelay?.unsubscribe();
                this.skipDelay = undefined;
            }

            play();
        }
    }

    startLivefeed(): void {
        // Get hidden systems from localStorage
        let hiddenSystems: Set<number> = new Set();
        try {
            const stored = window?.localStorage?.getItem(RdioScannerService.LOCAL_STORAGE_KEY_HIDDEN_SYSTEMS);
            if (stored) {
                const hiddenIds: number[] = JSON.parse(stored);
                hiddenSystems = new Set(hiddenIds);
            }
        } catch (error) {
            // Ignore errors reading hidden systems
        }

        // Build livefeed map, excluding hidden systems
        const lfm = Object.keys(this.livefeedMap).reduce((sysMap: { [key: number]: { [key: number]: boolean } }, sys) => {
            const systemId = +sys;
            // Skip hidden systems
            if (hiddenSystems.has(systemId)) {
                return sysMap;
            }
            
            sysMap[systemId] = Object.keys(this.livefeedMap[systemId]).reduce((tgMap: { [key: number]: boolean }, tg: string) => {
                tgMap[+tg] = this.livefeedMap[systemId][+tg].active;
                return tgMap;
            }, {});
            return sysMap;
        }, {});

        this.livefeedMode = RdioScannerLivefeedMode.Online;

        this.emitEvent({ livefeedMode: this.livefeedMode });

        this.sendtoWebsocket(WebsocketCommand.LivefeedMap, lfm);
    }

    stop(options?: { emit?: boolean }): void {
        if (this.audioSource) {
            this.audioSource.onended = null;
            this.audioSource.stop();
            this.audioSource.disconnect();
            this.audioSource = undefined;
            this.audioSourceStartTime = NaN;
        }

        if (this.call) {
            this.callPrevious = this.call;

            this.call = undefined;
        }

        if (typeof options?.emit !== 'boolean' || options.emit) {
            this.emitEvent({ call: this.call });
        }
    }

    stopLivefeed(): void {
        this.livefeedMode = RdioScannerLivefeedMode.Offline;

        this.clearQueue();

        this.emitEvent({ livefeedMode: this.livefeedMode, queue: 0 });

        this.stop();

        this.sendtoWebsocket(WebsocketCommand.LivefeedMap, null);
    }

    stopPlaybackMode(options?: { clearList?: boolean }): void {
        const clearList = options?.clearList ?? true;

        // Only stop playback mode if we're actually in playback mode
        // This prevents disabling live feed when search panel closes if we were never in playback mode
        if (this.livefeedMode !== RdioScannerLivefeedMode.Playback) {
            // Clear playback list even if not in playback mode (in case it exists)
            if (clearList) {
                this.playbackList = undefined;
            }
            return;
        }

        // Restore previous livefeed mode if it was saved (e.g., was Online before entering playback)
        if (this.livefeedModePriorToPlayback !== undefined) {
            this.livefeedMode = this.livefeedModePriorToPlayback;
            this.livefeedModePriorToPlayback = undefined;
            
            // If restoring to Online mode, restart livefeed
            if (this.livefeedMode === RdioScannerLivefeedMode.Online) {
                this.startLivefeed();
            }
        } else {
            // No previous mode saved, set to Offline (default)
            this.livefeedMode = RdioScannerLivefeedMode.Offline;
        }

        this.playbackRefreshing = false;
        this.isOneOffPlayback = false; // Reset one-off flag when stopping playback mode

        // Clear playback list when fully exiting archive playback (e.g. tab change).
        // When the user only stops the current call from a row button, keep the
        // list so the next Play can auto-advance through results again.
        if (clearList) {
            this.playbackList = undefined;
        }

        this.clearQueue();

        const event: RdioScannerEvent = { livefeedMode: this.livefeedMode, queue: 0 };
        if (clearList) {
            event.playbackList = undefined;
        }
        this.emitEvent(event);

        this.stop();
    }

    toggleCategory(category: RdioScannerCategory): void {
        const clearTimer = (lfm: RdioScannerLivefeed): void => {
            lfm.minutes = 0;
            lfm.timer?.unsubscribe();
            lfm.timer = undefined;
        };

        if (category) {
            if (this.livefeedMapPriorToHoldSystem) {
                this.livefeedMapPriorToHoldSystem = undefined;
            }

            if (this.livefeedMapPriorToHoldTalkgroup) {
                this.livefeedMapPriorToHoldTalkgroup = undefined;
            }

            // Save cleared hold states to local storage
            this.saveHoldStates();

            const status = category.status === RdioScannerCategoryStatus.On ? false : true;

            this.config?.systems.forEach((sys) => {
                sys.talkgroups?.forEach((tg) => {
                    const lfm = this.livefeedMap[sys.id][tg.id];

                    if (category.type == RdioScannerCategoryType.Group && tg.groups.includes(category.label)) {
                        clearTimer(lfm);
                        lfm.active = status;

                    } else if (category.type == RdioScannerCategoryType.Tag && tg.tag === category.label) {
                        clearTimer(lfm);
                        lfm.active = status;
                    }
                });
            });

            this.rebuildCategories();

            if (this.call && !this.livefeedMap[this.call.system] && this.livefeedMap[this.call.system][this.call.talkgroup]) {
                clearTimer(this.livefeedMap[this.call.system][this.call.talkgroup]);
                this.skip();
            }

            if (this.livefeedMode === RdioScannerLivefeedMode.Online) {
                this.startLivefeed();
            }

            this.saveLivefeedMap();

            this.cleanQueue();

            this.emitEvent({
                categories: this.categories,
                holdSys: false,
                holdTg: false,
                map: this.livefeedMap,
                queue: this.callQueue.length,
            });
        }
    }

    private bootstrapAudio(): void {
        const events = ['keydown', 'mousedown', 'touchstart'];

        const bootstrap = async () => {
            if (!this.audioContext) {
                this.audioContext = new (window.AudioContext || window.webkitAudioContext)({ latencyHint: 'playback' });
            }

            if (!this.oscillatorContext) {
                this.oscillatorContext = new (window.AudioContext || window.webkitAudioContext)({ latencyHint: 'interactive' });
            }

            if (this.audioContext) {
                const resume = () => {
                    if (!this.livefeedPaused) {
                        if (this.audioContext?.state === 'suspended') {
                            this.audioContext?.resume().then(() => resume());
                        }
                    }
                };

                await this.audioContext.resume();

                this.audioContext.onstatechange = () => resume();
            }

            if (this.oscillatorContext) {
                const resume = () => {
                    if (this.oscillatorContext?.state === 'suspended') {
                        this.oscillatorContext?.resume().then(() => resume());
                    }
                };

                await this.oscillatorContext.resume();

                this.oscillatorContext.onstatechange = () => resume();
            }

            if (this.audioContext && this.oscillatorContext) {
                events.forEach((event) => document.body.removeEventListener(event, bootstrap));
                
                // Create gain node if audio context exists but gain node doesn't
                if (this.audioContext && !this.audioGainNode) {
                    this.audioGainNode = this.audioContext.createGain();
                    this.audioGainNode.gain.value = this.volume;
                    this.audioGainNode.connect(this.audioContext.destination);
                }
            }
        };

        events.forEach((event) => document.body.addEventListener(event, bootstrap));
    }

    // Set volume (0.0 to 1.0)
    setVolume(volume: number): void {
        this.volume = Math.max(0, Math.min(1, volume)); // Clamp between 0 and 1
        if (this.audioGainNode) {
            this.audioGainNode.gain.value = this.volume;
        }
    }

    // Get current volume (0.0 to 1.0)
    getVolume(): number {
        return this.volume;
    }

    // Public method to force initialize audio (for PWA auto-start)
    async ensureAudioReady(): Promise<boolean> {
        try {
            // Create audio contexts if they don't exist
            if (!this.audioContext) {
                this.audioContext = new (window.AudioContext || window.webkitAudioContext)({ latencyHint: 'playback' });
            }

            if (!this.oscillatorContext) {
                this.oscillatorContext = new (window.AudioContext || window.webkitAudioContext)({ latencyHint: 'interactive' });
            }

            // Aggressively try to resume both contexts
            // In PWA standalone mode, this should work without user interaction
            const resumePromises: Promise<void>[] = [];

            if (this.audioContext) {
                resumePromises.push(this.audioContext.resume().catch(() => {
                    console.log('Audio context resume attempted');
                }));
            }

            if (this.oscillatorContext) {
                resumePromises.push(this.oscillatorContext.resume().catch(() => {
                    console.log('Oscillator context resume attempted');
                }));
            }

            await Promise.all(resumePromises);

            // Set up aggressive state change handlers that keep trying to resume
            if (this.audioContext) {
                const resume = () => {
                    if (!this.livefeedPaused && this.audioContext?.state === 'suspended') {
                        this.audioContext?.resume().then(() => resume()).catch(() => {});
                    }
                };
                this.audioContext.onstatechange = () => resume();
            }

            if (this.oscillatorContext) {
                const resume = () => {
                    if (this.oscillatorContext?.state === 'suspended') {
                        this.oscillatorContext?.resume().then(() => resume()).catch(() => {});
                    }
                };
                this.oscillatorContext.onstatechange = () => resume();
            }

            // Return true even if not running - in PWA mode it will often start as 'suspended' 
            // but work once audio actually needs to play
            console.log(`Audio state - audioContext: ${this.audioContext?.state}, oscillatorContext: ${this.oscillatorContext?.state}`);
            return true;
        } catch (error) {
            console.error('Failed to initialize audio:', error);
            return false;
        }
    }

    isAudioReady(): boolean {
        return !!(this.audioContext && this.audioContext.state === 'running' && 
                  this.oscillatorContext && this.oscillatorContext.state === 'running');
    }

    private cleanQueue(): void {
        const isActive = (call: RdioScannerCall) => {
            const lfm = (sys: number, tg: number): boolean => this.livefeedMap && this.livefeedMap[sys] && this.livefeedMap[sys][tg]?.active;
            let active = lfm(call.system, call.talkgroup);
            if (!active && Array.isArray(call.patches)) {
                for (let i = 0; i < call.patches.length; i++) {
                    active = lfm(call.system, call.patches[i]);
                    if (active) {
                        break;
                    }
                }
            }
            return active;
        };

        this.callQueue = this.callQueue.filter((call: RdioScannerCall) => isActive(call));

        if (this.call && !isActive(this.call)) {
            this.skip();
        }
    }

    private clearQueue(): void {
        this.callQueue.splice(0, this.callQueue.length);
    }

    private closeWebsocket(): void {
        this.clearConfigWatchdog();
        if (this.websocket instanceof WebSocket) {
            // Remove all event handlers first
            this.websocket.onclose = null;
            this.websocket.onerror = null;
            this.websocket.onmessage = null;
            this.websocket.onopen = null;

            // Only close if not already closed
            if (this.websocket.readyState !== WebSocket.CLOSED && this.websocket.readyState !== WebSocket.CLOSING) {
                try {
                    this.websocket.close(1000, 'Client closing connection');
                } catch (error) {
                    // Error closing WebSocket
                }
            }

            this.websocket = undefined;
            this.linked = false;
        }
    }

    private async download(call: RdioScannerCall): Promise<void> {
        if (call.audio) {
            let audioBytes: Uint8Array;
            let fileType = call.audioType || 'audio/*';

            if (call.audioType === 'EncryptedAES256GCM' && typeof call.audio.data === 'string') {
                const decrypted = await this.decryptAudio(call.audio.data);
                if (!decrypted) {
                    console.warn('[audio-enc] download decrypt failed');
                    return;
                }
                audioBytes = decrypted;
                // Use a generic audio type since we don't know the original MIME after decryption.
                fileType = 'audio/aac';
            } else {
                audioBytes = new Uint8Array(call.audio.data.length);
                for (let i = 0; i < call.audio.data.length; i++) {
                    audioBytes[i] = call.audio.data[i];
                }
            }

            const file = Array.from(audioBytes).reduce((str, val) => str += String.fromCharCode(val), '');
            const fileName = call.audioName || 'unknown.dat';
            const fileUri = `data:${fileType};base64,${window.btoa(file)}`;

            const el = this.document.createElement('a');

            el.style.display = 'none';

            el.setAttribute('href', fileUri);
            el.setAttribute('download', fileName);

            this.document.body.appendChild(el);

            el.click();

            this.document.body.removeChild(el);
        }
    }

    private getCall(id: number, flags?: WebsocketCallFlag): void {
        this.sendtoWebsocket(WebsocketCommand.Call, `${id}`, flags);
    }

    private getPlaybackQueueCount(id = this.call?.id || this.callPrevious?.id): number {
        let queueCount = 0;

        if (id && this.playbackList) {
            const index = this.playbackList.results.findIndex((call) => call.id === id);

            if (index !== -1) {
                if (this.playbackList.options.sort === -1) {
                    queueCount = this.playbackList.options.offset + index;

                } else {
                    queueCount = this.playbackList.count - this.playbackList.options.offset - index - 1;
                }
            }
        }

        return queueCount;
    }

    private initializeInstanceId(): void {
        this.instanceId = this.router.parseUrl(this.router.url).queryParams['id'] || this.instanceId;
    }

    private openWebsocket(): void {
        // Prevent multiple connections
        if (this.websocket && (this.websocket.readyState === WebSocket.CONNECTING || this.websocket.readyState === WebSocket.OPEN)) {
            return;
        }

        // Close any existing connection before creating a new one
        if (this.websocket) {
            this.closeWebsocket();
        }

        // Always use the root endpoint for WebSocket, regardless of current page URL
        // This ensures the WebSocket connects to the correct endpoint even if user is on /verify or other pages.
        // On ng serve (:4200–4299), connect straight to the Go API so the Angular live-reload
        // socket is not proxied/contended and the CFG watchdog does not reconnect every ~7s.
        const websocketUrl = this.getWebsocketUrl();

        try {
            this.websocket = new WebSocket(websocketUrl);

            this.websocket.onerror = (error: Event) => {
                // Error will be followed by onclose, so we don't need to handle reconnection here
            };

            this.websocket.onclose = (ev: CloseEvent) => {
                this.linked = false;
                this.emitEvent({ linked: this.linked });

                // Only reconnect if it wasn't a clean close (code 1000)
                // Note: We allow reconnection even if isReconnecting is true, because the previous reconnect attempt failed
                if (ev.code !== 1000) {
                    // Reset isReconnecting flag so we can schedule a new reconnect attempt
                    this.isReconnecting = false;
                    this.reconnectAttempts++;
                    // Retry quickly while the server may still be starting up.
                    timer(this.reconnectDelayMs()).subscribe(() => this.reconnectWebsocket());
                } else if (ev.code === 1000) {
                    this.reconnectAttempts = 0; // Reset on clean close
                    this.isReconnecting = false;
                }
            };

            this.websocket.onopen = () => {
                this.linked = true;
                this.isReconnecting = false;
                this.reconnectAttempts = 0; // Reset on successful connection
                this.emitEvent({ linked: this.linked });
                this.armConfigWatchdog();

            if (this.websocket instanceof WebSocket) {
                this.websocket.onmessage = (ev: MessageEvent) => {
                    try {
                        this.parseWebsocketMessage(ev.data);
                    } catch (error) {
                        // Don't close connection on parse error
                    }
                };
            }

                this.sendtoWebsocket(WebsocketCommand.Version);
                // When anonymous free listening is enabled the server never sends a PIN
                // challenge — it just answers CFG as free-tier. If we have a stored PIN
                // (e.g. after login reload), authenticate so OWNERS / paid groups get
                // their real features instead of staying stuck on free.
                const storedPin = this.readPin();
                if (storedPin && !this.pinExpired) {
                    this.authenticate(storedPin);
                } else {
                    this.sendtoWebsocket(WebsocketCommand.Config);
                }
            };
        } catch (error) {
            this.linked = false;
            this.isReconnecting = false;
            this.emitEvent({ linked: this.linked });
            // Schedule reconnect on error (keep trying every 2 seconds)
            this.reconnectAttempts++;
            timer(this.reconnectDelayMs()).subscribe(() => this.reconnectWebsocket());
        }
    }

    private reconnectDelayMs(): number {
        if (this.reconnectAttempts < 8) {
            return 750;
        }
        return this.reconnectDelay;
    }

    private clearConfigWatchdog(): void {
        if (this.configWatchdogTimer) {
            clearTimeout(this.configWatchdogTimer);
            this.configWatchdogTimer = null;
        }
        if (this.configRetryTimer) {
            clearTimeout(this.configRetryTimer);
            this.configRetryTimer = null;
        }
    }

    /** Re-request config (or reconnect) when the socket opens but CFG never arrives. */
    private armConfigWatchdog(): void {
        this.clearConfigWatchdog();
        this.configReceived = false;
        // Unauthenticated sessions get PIN instead of CFG — do not thrash-reconnect.
        if (this.awaitingPinAuth) {
            return;
        }
        this.configWatchdogTimer = setTimeout(() => {
            this.configWatchdogTimer = null;
            if (
                this.configReceived ||
                this.awaitingPinAuth ||
                this.websocket?.readyState !== WebSocket.OPEN
            ) {
                return;
            }
            this.sendtoWebsocket(WebsocketCommand.Config);
            this.configRetryTimer = setTimeout(() => {
                this.configRetryTimer = null;
                if (!this.configReceived && !this.awaitingPinAuth) {
                    this.reconnectWebsocket();
                }
            }, 4000);
        }, 3000);
    }

    private parseWebsocketMessage(message: string): void {
        let parsedMessage: any;
        try {
            parsedMessage = JSON.parse(message);
        } catch (error) {
            return;
        }

        if (Array.isArray(parsedMessage)) {
            const message = parsedMessage;
            switch (message[0]) {
                case WebsocketCommand.Alert:
                    if (message[1] !== null) {
                        const alertData = message[1];
                        this.emitEvent({ alert: alertData });
                    }
                    break;
                case WebsocketCommand.Incident:
                    if (message[1] !== null) {
                        this.emitEvent({ incident: message[1] });
                    }
                    break;
                case WebsocketCommand.IncidentGroup:
                    if (message[1] !== null) {
                        this.emitEvent({ incidentGroup: message[1] });
                    }
                    break;
                case WebsocketCommand.Call:
                    if (message[1] !== null) {
                        const call: RdioScannerCall = message[1];
                        const flag: string = message[2];

                        if (flag === WebsocketCallFlag.Download) {
                            this.download(message[1]);

                        } else if (flag === WebsocketCallFlag.Play && call.id === this.playbackPending) {
                            this.playbackPending = undefined;

                            this.queue(this.transformCall(call), { priority: true });

                        } else {
                            this.queue(this.transformCall(call));
                        }

                        // Restore hold states if we have pending holds and this is the first call
                        if ((this.pendingHoldSys || this.pendingHoldTg) && this.livefeedMap && !this.call) {
                            this.restoreHoldStates(call);
                        }
                    }

                    break;

                case WebsocketCommand.Error:
                    // Handle server errors (e.g., delayed calls, access denied, etc.)
                    const errorMessage = message[1] || 'An error occurred';
                    console.error('Server error:', errorMessage);
                    
                    // Emit error event for UI to display
                    this.linked = true;
                    this.emitEvent({
                        error: errorMessage,
                        linked: this.linked
                    });
                    
                    break;

                case WebsocketCommand.Config: {
                    const config = message[1];
                    
                    if (!config) {
                        return;
                    }

                    setInstanceTimeZone(config.timeZone);

                    try {
                        this.configReceived = true;
                        this.awaitingPinAuth = false;
                        this.clearConfigWatchdog();
                        this.config = {
                        alerts: config.alerts,
                        branding: typeof config.branding === 'string' ? config.branding : '',
                        email: typeof config.email === 'string' ? config.email : '',
                        groups: typeof config.groups !== null && typeof config.groups === 'object' ? config.groups : {},
                        groupsData: Array.isArray(config.groupsData) ? config.groupsData : [],
                        keypadBeeps: config.keypadBeeps !== null && typeof config.keypadBeeps === 'object' ? config.keypadBeeps : {},
                        options: typeof config.options === 'object' && config.options !== null ? config.options : undefined,
                        playbackGoesLive: typeof config.playbackGoesLive === 'boolean' ? config.playbackGoesLive : false,
                        showListenersCount: typeof config.showListenersCount === 'boolean' ? config.showListenersCount : false,
                        systems: Array.isArray(config.systems) ? config.systems.slice() : [],
                        tags: typeof config.tags !== null && typeof config.tags === 'object' ? config.tags : {},
                        tagsData: Array.isArray(config.tagsData) ? config.tagsData : [],
                        time12hFormat: typeof config.time12hFormat === 'boolean' ? config.time12hFormat : false,
                        timeZone: typeof config.timeZone === 'string' ? config.timeZone : '',
                        userSettings: typeof config.userSettings === 'object' && config.userSettings !== null ? config.userSettings : undefined,
                        publicApiEnabled: typeof config.publicApiEnabled === 'boolean' ? config.publicApiEnabled : false,
                        delayModerator: config.delayModerator === true,
                        adminPermissions: Array.isArray(config.adminPermissions) ? config.adminPermissions : [],
                        publicApiCapabilities: typeof config.publicApiCapabilities === 'object' && config.publicApiCapabilities !== null
                            ? config.publicApiCapabilities
                            : undefined,
                    };
                        this.savePublicApiEnabled(!!this.config.publicApiEnabled);

                        this.rebuildLivefeedMap();

                        if (this.livefeedMode === RdioScannerLivefeedMode.Online) {
                            this.startLivefeed();
                        }

                        // Initiate ECDH key exchange with relay server if audio encryption is enabled.
                        const opts = config.options;
                        if (opts?.audioEncryptionEnabled && opts?.relayServerURL && opts?.audioClientToken && !this.audioDecryptionKey) {
                            this.initAudioEncryption(opts.relayServerURL, opts.audioClientToken);
                        }

                        this.linked = true;
                        this.pinExpired = false; // Reset expired flag on successful config
                        this.emitEvent({
                            auth: false,
                            categories: this.categories,
                            config: this.config,
                            holdSys: !!this.livefeedMapPriorToHoldSystem,
                            holdTg: !!this.livefeedMapPriorToHoldTalkgroup,
                            linked: this.linked,
                            map: this.livefeedMap,
                        });
                    } catch (error) {
                        // Don't close connection on config error
                    }

                    break;
                }

                case WebsocketCommand.Expired:
                    this.pinExpired = true;
                    this.awaitingPinAuth = true;
                    this.clearConfigWatchdog();
                    this.emitEvent({ auth: true, expired: true });

                    break;

                case WebsocketCommand.ListCall:
                    this.playbackList = message[1];

                    if (this.playbackList) {
                        this.playbackList.results = this.playbackList.results.map((call) => this.transformCall(call));

                        this.emitEvent({ playbackList: this.playbackList });

                        // Only auto-advance if we're in playback mode AND this is NOT a one-off playback
                        // This prevents auto-advancing when a ListCall arrives during a one-off playback from alerts
                        if (this.livefeedMode === RdioScannerLivefeedMode.Playback && !this.isOneOffPlayback) {
                            this.playbackNextCall();
                        }
                    }

                    break;

                case WebsocketCommand.ListenersCount:
                    this.emitEvent({ listeners: message[1] });

                    break;

            case WebsocketCommand.PinSet: {
                const payload = message[1];
                if (typeof payload === 'string' && payload.length > 0) {
                    this.savePin(payload);
                    this.pinExpired = false; // Reset expired flag when new PIN is set
                }
                break;
            }

                case WebsocketCommand.Max:
                    // message[1] contains the connection limit
                    const connectionLimit = message[1] || 0;
                    this.awaitingPinAuth = true;
                    this.clearConfigWatchdog();
                    this.emitEvent({ auth: true, tooMany: true, connectionLimit: connectionLimit });

                    break;

                case WebsocketCommand.Pin:
                    // Server is requesting PIN authentication — CFG will not arrive until we auth.
                    // Clear the CFG watchdog so we don't reconnect every ~7s on the login/signup screen.
                    this.awaitingPinAuth = true;
                    this.clearConfigWatchdog();

                    // Try to authenticate automatically with stored PIN
                    // BUT: Don't send PIN if it's expired (to prevent loop)
                    if (this.pinExpired) {
                        this.emitEvent({ auth: true, expired: true });
                        break;
                    }
                    
                    const storedPin = this.readPin();
                    if (storedPin) {
                        this.authenticate(storedPin);
                        // Don't emit auth event here - wait for server response (either success or MAX)
                    } else {
                        this.emitEvent({ auth: true });
                    }

                    break;

                case WebsocketCommand.Version: {
                    const data = message[1];

                    if (data !== null && typeof data === 'object') {
                        const branding = data['branding'];
                        const email = data['email'];
                        const version = data['version'];

                        if (typeof branding === 'string') {
                            this.config.branding = branding;
                        }

                        if (typeof email === 'string') {
                            this.config.email = email;
                        }

                        // The server is the source of truth for the running
                        // version (server/version.go). The client's
                        // package.json is only a build-time fallback.
                        if (typeof version === 'string') {
                            this.config.version = version;
                        }

                        if (this.config.branding || this.config.email || this.config.version) {
                            this.emitEvent({ config: this.config });
                        }
                    }

                    break;
                }
            }
        }
    }

    isLinked(): boolean {
        return this.linked;
    }

    private async playAlert(call: RdioScannerCall): Promise<void> {
        if (this.config.alerts) {
            let alert: string | undefined;

            call?.talkgroupData?.groups.some((label) => {
                const group = this.config.groupsData?.find((group) => group.label == label);

                if (group && group.alert) {
                    alert = group.alert;

                    return true;
                }

                return false;
            });

            if (!alert) {
                const tag = this.config.tagsData?.find((tag) => tag.label == call.talkgroupData?.tag);

                if (tag && tag.alert) alert = tag.alert;
            }

            if (!alert) alert = call.systemData?.alert;

            if (!alert) alert = call.talkgroupData?.alert;

            if (alert) await this.playOscillatorSequence(this.config.alerts[alert]);
            console.log(alert);
        }
    }

    private playbackNextCall(): void {
        if (this.call || this.livefeedMode !== RdioScannerLivefeedMode.Playback || !this.playbackList || this.playbackPending) {
            return;
        }

        const index = this.playbackList.results.findIndex((call) => call.id === this.callPrevious?.id);

        if (this.playbackList.options.sort === -1) {
            if (index === -1) {
                this.loadAndPlay(this.playbackList.results[this.playbackList.results.length - 1].id);

            } else if (index === 0) {
                if (this.playbackList.options.offset < this.playbackList.options.limit) {
                    if (this.playbackRefreshing) {
                        this.stopPlaybackMode();

                        if (this.config.playbackGoesLive) {
                            this.startLivefeed();
                        }

                    } else {
                        this.playbackRefreshing = true;
                        this.searchCalls(this.playbackList.options);
                    }

                } else {
                    this.searchCalls(Object.assign({}, this.playbackList.options, {
                        offset: this.playbackList.options.offset - this.playbackList.options.limit,
                    }));
                }

            } else {
                this.loadAndPlay(this.playbackList.results[index - 1].id);
            }

        } else {
            if (index === -1) {
                this.loadAndPlay(this.playbackList.results[0].id);

            } else if (index === this.playbackList.results.length - 1) {
                if (this.playbackList.hasMore) {
                    this.searchCalls(Object.assign({}, this.playbackList.options, {
                        offset: this.playbackList.results.length,
                    }));

                } else if (this.playbackList.options.offset > 0
                    && this.playbackList.options.offset < (this.playbackList.count - this.playbackList.options.limit)) {
                    this.searchCalls(Object.assign({}, this.playbackList.options, {
                        offset: this.playbackList.options.offset + this.playbackList.options.limit,
                    }));

                } else if (this.playbackRefreshing) {
                    this.stopPlaybackMode();

                    if (this.config.playbackGoesLive) {
                        this.startLivefeed();
                    }

                } else {
                    this.playbackRefreshing = true;
                    this.searchCalls(this.playbackList.options);
                }

            } else {
                this.loadAndPlay(this.playbackList.results[index + 1].id);
            }
        }
    }

    private playOscillatorSequence(seq: RdioScannerOscillatorData[]): Promise<void> {
        return new Promise((resolve) => {
            const context = this.oscillatorContext;

            if (!context || !seq) {
                resolve();

                return;
            }

            const gn = context.createGain();

            gn.gain.value = .1;

            gn.connect(context.destination);

            seq.forEach((data, index) => {
                const osc = context.createOscillator();

                osc.connect(gn);

                osc.frequency.value = data.frequency;

                osc.type = data.type;

                if (index === seq.length - 1) {
                    osc.onended = () => resolve();
                }

                osc.start(context.currentTime + data.begin);

                osc.stop(context.currentTime + data.end);
            });
        });
    }

    private readLivefeedMap(): void {
        try {
            let lfm: { [key: number]: { [key: number]: boolean } } = {};

            let store = window?.localStorage?.getItem(`${RdioScannerService.LOCAL_STORAGE_KEY_LFM}-${this.instanceId}`);

            if (store !== null) {
                lfm = JSON.parse(store);

            } else {
                store = window?.localStorage?.getItem(RdioScannerService.LOCAL_STORAGE_KEY_LEGACY);

                if (store !== null) {
                    lfm = JSON.parse(store);
                }
            }

            Object.keys(lfm ?? {}).forEach((sys: string) => {
                Object.keys(lfm[+sys]).forEach((tg) => {
                    if (!this.livefeedMap[+sys]) this.livefeedMap[+sys] = {};
                    if (!this.livefeedMap[+sys][+tg]) this.livefeedMap[+sys][+tg] = {} as RdioScannerLivefeed;
                    this.livefeedMap[+sys][+tg].active = lfm[+sys][+tg];
                });
            });

        } catch (_) {
            //
        }
    }

    private rebuildCategories(): void {
        this.categories = Object.keys(this.config.groups || []).map((label) => {
            const allOff = Object.keys(this.config.groups[label]).map((sys) => +sys)
                .every((sys: number) => this.config.groups[label] && this.config.groups[label][sys]
                    .every((tg) => this.livefeedMap[sys] && !this.livefeedMap[sys][tg].active));

            const allOn = Object.keys(this.config.groups[label]).map((sys) => +sys)
                .every((sys: number) => this.config.groups[label] && this.config.groups[label][sys]
                    .every((tg) => this.livefeedMap[sys] && this.livefeedMap[sys][tg].active));

            const status = allOff ? RdioScannerCategoryStatus.Off : allOn ? RdioScannerCategoryStatus.On : RdioScannerCategoryStatus.Partial;

            return { label, status, type: RdioScannerCategoryType.Group };
        })

        this.categories.sort((a, b) => a.label.localeCompare(b.label));
    }

    private rebuildLivefeedMap(): void {
        // No Channels picker: force all scoped talkgroups on for listening.
        const forceAllChannels = this.config?.options?.features?.channels === false;
        const currentKeys = new Set<string>();

        const lfm = this.config.systems.reduce((sysMap, sys) => {
            sysMap[sys.id] = sys.talkgroups.reduce((tgMap, tg) => {
                const group = this.categories.find((cat) => tg.groups.includes(cat.label));
                const tag = this.categories.find((cat) => cat.label === tg.tag);
                const key = `${sys.id}:${tg.id}`;
                currentKeys.add(key);

                // Check if this talkgroup exists in the saved livefeed map
                // Use explicit undefined check to handle falsy values correctly
                const existsInSavedMap = this.livefeedMap[sys.id] !== undefined &&
                                        this.livefeedMap[sys.id][tg.id] !== undefined;
                // Re-entering scope (e.g. system re-added to a usergroup) must honor the
                // group toggle instead of stale localStorage active:true.
                const newlyInScope = this.hasScopedLivefeedBaseline &&
                    !this.previousScopedLivefeedKeys.has(key);

                if (forceAllChannels) {
                    tgMap[tg.id] = { active: true } as RdioScannerLivefeed;
                } else {
                    tgMap[tg.id] = existsInSavedMap && !newlyInScope
                        ? this.livefeedMap[sys.id][tg.id]
                        : {
                            active: false,
                        } as RdioScannerLivefeed;
                }

                return tgMap;
            }, sysMap[sys.id] || {} as { [key: number]: RdioScannerLivefeed });
            return sysMap;
        }, {} as RdioScannerLivefeedMap);

        this.previousScopedLivefeedKeys = currentKeys;
        this.hasScopedLivefeedBaseline = true;

        if (this.livefeedMapPriorToHoldSystem != null) {
            this.livefeedMapPriorToHoldSystem = lfm;
        } else if (this.livefeedMapPriorToHoldTalkgroup != null) {
            this.livefeedMapPriorToHoldTalkgroup = lfm;
        } else {
            this.livefeedMap = lfm;
        }

        this.saveLivefeedMap();

        this.rebuildCategories();
    }

    reconnectWebsocket(): void {
        if (this.isReconnecting) {
            return;
        }

        this.isReconnecting = true;
        this.closeWebsocket();

        // Small delay to ensure the previous connection is fully closed
        timer(500).subscribe(() => {
            this.openWebsocket();
        });
    }

    /** WebSocket URL for the Go server (bypasses ng-serve proxy in development). */
    private getWebsocketUrl(): string {
        const { protocol, hostname, port, origin } = window.location;
        if (/^42\d{2}$/.test(port)) {
            const wsProtocol = protocol === 'https:' ? 'wss:' : 'ws:';
            return withListenLink(`${wsProtocol}//${hostname}:3000`);
        }
        return withListenLink(origin.replace(/^http/, 'ws'));
    }

    private saveLivefeedMap(): void {
        const lfm = Object.keys(this.livefeedMap).reduce((sysMap: { [key: number]: { [key: number]: boolean } }, sys: string) => {
            sysMap[+sys] = Object.keys(this.livefeedMap[+sys]).reduce((tgMap: { [key: number]: boolean }, tg: string) => {
                tgMap[+tg] = this.livefeedMap[+sys][+tg].active;
                return tgMap;
            }, {});
            return sysMap;
        }, {});

        window?.localStorage?.setItem(`${RdioScannerService.LOCAL_STORAGE_KEY_LFM}-${this.instanceId}`, JSON.stringify(lfm));
    }

    private sendtoWebsocket(command: string, payload?: unknown, flags?: string): void {
        if (this.websocket?.readyState === 1) {
            const message: unknown[] = [command];

            if (payload) {
                message.push(payload);
            }

            if (flags !== null && flags !== undefined) {
                message.push(flags);
            }

            this.websocket.send(JSON.stringify(message));
        }
    }


    /** Air time in ms for live-queue ordering (past/reconnect intake). */
    private callAirTimeMs(call: RdioScannerCall): number | null {
        const raw = call?.dateTime;
        if (raw == null) {
            return null;
        }
        const ms = raw instanceof Date ? raw.getTime() : new Date(raw).getTime();
        return Number.isFinite(ms) ? ms : null;
    }

    private transformCall(call: RdioScannerCall): RdioScannerCall {
        if (call && Array.isArray(this.config?.systems)) {
            call.systemData = this.config.systems.find((system) => system.id === call.system);

            if (Array.isArray(call.systemData?.talkgroups)) {
                call.talkgroupData = call.systemData?.talkgroups.find((talkgroup) => talkgroup.id === call.talkgroup);
            }

            if (call.talkgroupData?.frequency) {
                call.frequency = call.talkgroupData.frequency;
            }

            call.groupsData = this.config.groupsData.filter((gd) => call.talkgroupData?.groups.some((l) => l === gd.label));

            call.tagData = this.config.tagsData.find((td) => td.label === call.talkgroupData?.tag);

            // Resolve site data if call has a site (siteRef) and system has sites
            if (call.site && call.systemData && (call.systemData as any).sites) {
                const sites = (call.systemData as any).sites;
                if (Array.isArray(sites)) {
                    const site = sites.find((s: any) => s.siteRef === call.site);
                    if (site) {
                        call.siteData = {
                            id: site.id || 0,
                            label: site.label || '',
                            siteRef: site.siteRef || call.site,
                            systemId: call.systemData.id
                        };
                    }
                }
            }
        }

        return call;
    }

    private restoreHoldStates(call: RdioScannerCall): void {
        if (this.pendingHoldSys) {
            this.holdSystem({ resubscribe: false });
            this.pendingHoldSys = false;
        }

        if (this.pendingHoldTg) {
            this.holdTalkgroup({ resubscribe: false });
            this.pendingHoldTg = false;
        }
    }

    // Performs ECDH P-256 key exchange with the relay server to obtain the master
    // AES-256-GCM audio decryption key. The raw key is never transmitted — it
    // arrives wrapped in a HKDF-derived AES-GCM envelope.
    private async initAudioEncryption(relayUrl: string, clientToken: string): Promise<void> {
        try {
            // Generate an ephemeral ECDH P-256 key pair.
            const keyPair = await crypto.subtle.generateKey(
                { name: 'ECDH', namedCurve: 'P-256' },
                false,
                ['deriveKey', 'deriveBits'],
            );

            // Export our public key in uncompressed raw format (65 bytes).
            const rawPubKey = await crypto.subtle.exportKey('raw', keyPair.publicKey);
            const pubKeyB64 = btoa(String.fromCharCode(...new Uint8Array(rawPubKey)));

            // POST to relay key-exchange endpoint.
            const response = await fetch(`${relayUrl.replace(/\/$/, '')}/api/audio/key-exchange`, {
                method: 'POST',
                headers: {
                    'Content-Type': 'application/json',
                    'Authorization': `Bearer ${clientToken}`,
                },
                body: JSON.stringify({ public_key: pubKeyB64 }),
            });

            if (!response.ok) {
                console.warn('[audio-enc] relay key exchange failed:', response.status);
                return;
            }

            const kxResp: { public_key: string; wrapped_key: string } = await response.json();

            // Import the relay server's ephemeral public key.
            const serverPubKeyBytes = Uint8Array.from(atob(kxResp.public_key), c => c.charCodeAt(0));
            const serverPubKey = await crypto.subtle.importKey(
                'raw',
                serverPubKeyBytes,
                { name: 'ECDH', namedCurve: 'P-256' },
                false,
                [],
            );

            // Derive the ECDH shared secret bits (32 bytes for P-256).
            const sharedBits = await crypto.subtle.deriveBits(
                { name: 'ECDH', public: serverPubKey },
                keyPair.privateKey,
                256,
            );

            // Derive the wrapping key from the shared secret using HKDF-SHA-256
            // with the same label used by the relay server.
            const sharedKeyMaterial = await crypto.subtle.importKey(
                'raw', sharedBits, { name: 'HKDF' }, false, ['deriveKey'],
            );
            const wrappingKey = await crypto.subtle.deriveKey(
                {
                    name: 'HKDF',
                    hash: 'SHA-256',
                    salt: new Uint8Array(0),
                    info: new TextEncoder().encode('tlr-audio-key-wrap-v1'),
                },
                sharedKeyMaterial,
                { name: 'AES-GCM', length: 256 },
                true,
                ['decrypt'],
            );

            // Unwrap the master AES key: format is nonce (12 bytes) || ciphertext.
            const wrappedKeyBytes = Uint8Array.from(atob(kxResp.wrapped_key), c => c.charCodeAt(0));
            const nonce = wrappedKeyBytes.slice(0, 12);
            const ciphertext = wrappedKeyBytes.slice(12);

            const wrappingKeyRaw = await crypto.subtle.exportKey('raw', wrappingKey);
            const wrappingKeyForDecrypt = await crypto.subtle.importKey(
                'raw', wrappingKeyRaw, { name: 'AES-GCM' }, false, ['decrypt'],
            );

            const masterKeyBytes = await crypto.subtle.decrypt(
                { name: 'AES-GCM', iv: nonce },
                wrappingKeyForDecrypt,
                ciphertext,
            );

            // Import master key as a non-extractable CryptoKey for audio decryption.
            this.audioDecryptionKey = await crypto.subtle.importKey(
                'raw',
                masterKeyBytes,
                { name: 'AES-GCM' },
                false,
                ['decrypt'],
            );

            console.info('[audio-enc] audio decryption key loaded');
        } catch (err) {
            console.warn('[audio-enc] key exchange error:', err);
        }
    }

    // Decrypts an AES-256-GCM encrypted audio payload.
    // The payload is base64(nonce[12] || ciphertext).
    // Returns the decrypted bytes as a Uint8Array, or null on failure.
    private async decryptAudio(b64Payload: string): Promise<Uint8Array | null> {
        if (!this.audioDecryptionKey) {
            console.warn('[audio-enc] no decryption key available');
            return null;
        }
        try {
            const data = Uint8Array.from(atob(b64Payload), c => c.charCodeAt(0));
            const nonce = data.slice(0, 12);
            const ciphertext = data.slice(12);
            const plaintext = await crypto.subtle.decrypt(
                { name: 'AES-GCM', iv: nonce },
                this.audioDecryptionKey,
                ciphertext,
            );
            return new Uint8Array(plaintext);
        } catch (err) {
            console.warn('[audio-enc] audio decrypt failed:', err);
            return null;
        }
    }
}
