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

import { Component, ElementRef, HostListener, OnDestroy, OnInit, ChangeDetectionStrategy } from '@angular/core';
import { ActivatedRoute } from '@angular/router';
import { MatSnackBar } from '@angular/material/snack-bar';
import { timer } from 'rxjs';
import { RdioScannerEvent, RdioScannerLivefeedMode } from './rdio-scanner';
import { RdioScannerService } from './rdio-scanner.service';
import { SettingsService } from './settings/settings.service';
import { RdioScannerNativeComponent } from './native/native.component';
import { isMobileRestrictedBrowser } from './mobile-browser.util';
import { AppFontService } from './app-font.service';
import { AppAccentService } from './app-accent.service';
import { clearListenLinkToken, withListenLink } from './listen-link';

@Component({
    selector: 'rdio-scanner',
    styleUrls: ['./rdio-scanner.component.scss'],
    templateUrl: './rdio-scanner.component.html',
    changeDetection: ChangeDetectionStrategy.Eager,
    standalone: false
})
export class RdioScannerComponent implements OnDestroy, OnInit {
    private eventSubscription;

    private livefeedMode: RdioScannerLivefeedMode = RdioScannerLivefeedMode.Offline;
    
    userRegistrationEnabled = false;
    userAuthenticated = false;
    freeListening = false;
    showSubscribeAuth = false;
    /** Free listeners asked to sign up (Upgrade, Sign up) rather than log in. */
    authPreferRegister = true;
    private pinAuthRequired = false;
    private connectionLimitAlertShown = false;

    /** Mobile browsers cannot use the scanner UI; see mobile-web-hub. */
    readonly isMobileRestrictedBrowser = isMobileRestrictedBrowser();

    constructor(
        private matSnackBar: MatSnackBar,
        private ngElementRef: ElementRef,
        private rdioScannerService: RdioScannerService,
        private settingsService: SettingsService,
        private route: ActivatedRoute,
        private appFontService: AppFontService,
        private appAccentService: AppAccentService,
    ) {
        this.eventSubscription = this.rdioScannerService.event.subscribe((event: RdioScannerEvent) => this.eventHandler(event));

        const initialConfig = (window as any)?.initialConfig;
        if (initialConfig?.options) {
            this.userRegistrationEnabled = !!initialConfig.options.userRegistrationEnabled;

            if (this.userRegistrationEnabled) {
                // Check if we're coming from a route that requires explicit authentication
                // (like /verify) - if so, don't auto-authenticate even if PIN exists
                const currentPath = this.route.snapshot.url.map(segment => segment.path).join('/');
                const requiresExplicitAuth = currentPath === 'verify' || 
                                            this.route.snapshot.queryParams['verify'] || 
                                            this.route.snapshot.queryParams['token'];
                
                if (!requiresExplicitAuth) {
                    const savedPin = this.rdioScannerService.readPin?.();
                    if (savedPin) {
                        this.userAuthenticated = true;
                        this.pinAuthRequired = false;
                    } else {
                        this.pinAuthRequired = true;
                    }
                } else {
                    // Coming from verify or similar route - require explicit authentication
                    this.userAuthenticated = false;
                    this.pinAuthRequired = true;
                }
            }
        }
    }

    onUserAuthenticated(): void {
        console.log('User authenticated, switching to main component');
        this.userAuthenticated = true;
        this.pinAuthRequired = false;
        this.showSubscribeAuth = false;
        this.freeListening = false;
        if (!this.tryAuthenticateWithStoredPin()) {
            console.warn('No stored PIN available immediately after login; waiting for server challenge.');
        }
    }

    onRequestSubscribe(): void {
        this.authPreferRegister = true;
        this.showSubscribeAuth = true;
    }

    onRequestLogin(): void {
        this.authPreferRegister = false;
        this.showSubscribeAuth = true;
    }

    @HostListener('window:beforeunload', ['$event'])
    exitNotification(event: BeforeUnloadEvent): void {
        if (this.livefeedMode !== RdioScannerLivefeedMode.Offline) {
            event.preventDefault();

            event.returnValue = 'Live Feed is ON, do you really want to leave?';
        }
    }

    ngOnDestroy(): void {
        this.eventSubscription.unsubscribe();
    }

    ngOnInit(): void {
        // Re-apply after .scanner-shell exists (APP_INITIALIZER may run before it mounts).
        this.appFontService.apply(this.appFontService.getCurrentFont());
        this.appAccentService.setSiteColor(this.appAccentService.getSiteColor());

        // Know about free listening before CFG so we don't flash the auth wall.
        fetch(withListenLink('/api/ready'), { cache: 'no-store' })
            .then((r) => r.ok ? r.json() : null)
            .then((body: { freeListening?: boolean; listenLinkInvalid?: boolean } | null) => {
                if (body?.listenLinkInvalid) {
                    clearListenLinkToken();
                }
                if (body?.freeListening) {
                    this.freeListening = true;
                    this.pinAuthRequired = false;
                }
            })
            .catch(() => { /* CFG will still set this */ });

        /*
         * BEGIN OF RED TAPE:
         * 
         * By modifying, deleting or disabling the following lines, you harm
         * the open source project and its author.  Rdio Scanner represents a lot of
         * investment in time, support, testing and hardware.
         * 
         * Be respectful, sponsor the project, use native apps when possible.
         * 
         */
        timer(10000).subscribe(() => {
            if (this.isMobileRestrictedBrowser) {
                return;
            }
            const ua: string = navigator.userAgent;

            if (ua.includes('Android') || ua.includes('iPad') || ua.includes('iPhone')) {
                this.matSnackBar.openFromComponent(RdioScannerNativeComponent);
            }
        });
        /**
         * END OF RED TAPE.
         */
    }

    start(): void {
        this.rdioScannerService.startLivefeed();
    }

    stop(): void {
        this.rdioScannerService.stopLivefeed();
    }

    toggleFullscreen(): void {
        if (document.fullscreenElement) {
            const el: {
                exitFullscreen?: () => void;
                mozCancelFullScreen?: () => void;
                msExitFullscreen?: () => void;
                webkitExitFullscreen?: () => void;
            } = document;

            if (el.exitFullscreen) {
                el.exitFullscreen();

            } else if (el.mozCancelFullScreen) {
                el.mozCancelFullScreen();

            } else if (el.msExitFullscreen) {
                el.msExitFullscreen();

            } else if (el.webkitExitFullscreen) {
                el.webkitExitFullscreen();
            }

        } else {
            const el = this.ngElementRef.nativeElement;

            if (el.requestFullscreen) {
                el.requestFullscreen();

            } else if (el.mozRequestFullScreen) {
                el.mozRequestFullScreen();

            } else if (el.msRequestFullscreen) {
                el.msRequestFullscreen();

            } else if (el.webkitRequestFullscreen) {
                el.webkitRequestFullscreen();
            }
        }
    }

    private eventHandler(event: RdioScannerEvent): void {
        if (event.livefeedMode) {
            this.livefeedMode = event.livefeedMode;
        }
        
        if ('auth' in event) {
            if (event.auth) {
                // Check if too many connections
                if (event.tooMany) {
                    console.log('Connection rejected: too many concurrent connections');
                    
                    // Clear PIN immediately to prevent retries
                    this.rdioScannerService.clearPin();
                    
                    // Update state immediately
                    this.pinAuthRequired = true;
                    this.userAuthenticated = false;
                    
                    // Show browser alert with helpful message (only once)
                    if (!this.connectionLimitAlertShown) {
                        this.connectionLimitAlertShown = true;
                        
                        const limit = event.connectionLimit || 0;
                        const limitText = limit > 0 ? `Your connection limit is ${limit}.` : '';
                        const message = `You have reached your connection limit. ${limitText}\n\nPlease close any other active sessions, reload this page, and try logging in again.`;
                        alert(message);
                        
                        // Reset the flag after 10 seconds in case they want to try again
                        setTimeout(() => {
                            this.connectionLimitAlertShown = false;
                        }, 10000);
                    }
                    
                    return;
                }
                
                // Try to authenticate - the service will handle not sending PIN if expired
                const authenticated = this.tryAuthenticateWithStoredPin();
                if (authenticated) {
                    console.log('Submitted stored PIN in response to websocket challenge');
                }

                this.pinAuthRequired = !authenticated;
                this.userAuthenticated = authenticated;

            } else {
                this.pinAuthRequired = false;
                this.userAuthenticated = true;
            }
        }
        
        // Handle expired PIN - don't force re-authentication, let them stay logged in
        // but the main component will block access and show checkout
        if ('expired' in event && event.expired === true) {
            console.log('PIN expired, user will be locked out but can stay logged in');
            // Don't clear PIN or force re-auth - let them stay logged in
            // The main component will handle blocking access
        }
        
        if ('config' in event) {
            const siteAccent = event.config?.options?.uiAccentColor;
            if (typeof siteAccent === 'string' && siteAccent) {
                this.appAccentService.setSiteColor(siteAccent);
            }
            const userSettings = event.config?.userSettings;
            if (userSettings && 'uiAccentColor' in userSettings) {
                const userAccent = userSettings['uiAccentColor'];
                this.appAccentService.setUserColor(typeof userAccent === 'string' ? userAccent : '');
            }
            // VER-only updates omit options — don't clobber registration state with false.
            if (event.config?.options && 'userRegistrationEnabled' in event.config.options) {
                this.userRegistrationEnabled = !!event.config.options.userRegistrationEnabled;
            }
            if (event.config?.options && 'freeListening' in event.config.options) {
                this.freeListening = !!event.config.options.freeListening;
                if (this.freeListening) {
                    this.pinAuthRequired = false;
                }
            }

            if (this.userRegistrationEnabled && !this.freeListening) {
                // Check if we're coming from a route that requires explicit authentication
                // (like /verify) - if so, don't auto-authenticate even if PIN exists
                const currentPath = this.route.snapshot.url.map(segment => segment.path).join('/');
                const requiresExplicitAuth = currentPath === 'verify' || 
                                            this.route.snapshot.queryParams['verify'] || 
                                            this.route.snapshot.queryParams['token'];
                
                if (!requiresExplicitAuth) {
                    const savedPin = this.rdioScannerService.readPin?.();
                    if (savedPin) {
                        this.userAuthenticated = true;
                        this.pinAuthRequired = false;
                    } else {
                        this.userAuthenticated = false;
                        this.pinAuthRequired = true;
                    }
                } else {
                    // Coming from verify or similar route - require explicit authentication
                    this.userAuthenticated = false;
                    this.pinAuthRequired = true;
                }
            } else {
                this.pinAuthRequired = false;
            }
        }
    }

    hasVerificationToken(): boolean {
        const token = this.route.snapshot.queryParams['verify'] || this.route.snapshot.queryParams['token'];
        return !!token;
    }

    get authRequired(): boolean {
        // Free-group anonymous listening skips the signup/PIN wall.
        if (this.freeListening && !this.userAuthenticated) {
            return false;
        }
        return this.userRegistrationEnabled || this.pinAuthRequired;
    }

    private tryAuthenticateWithStoredPin(): boolean {
        const savedPin = this.rdioScannerService.readPin?.();
        if (!savedPin) {
            return false;
        }
        this.rdioScannerService.authenticate(savedPin);

        return true;
    }

    onSignOut(): void {
        this.userAuthenticated = false;
        this.showSubscribeAuth = false;

        // Disconnect WebSocket connection and clear PIN
        this.rdioScannerService.disconnect();

        // Stop livefeed if running
        this.stop();

        // Re-enter as anonymous free listener when a free group is configured;
        // otherwise show the signup/login wall.
        fetch(withListenLink('/api/ready'), { cache: 'no-store' })
            .then((r) => r.ok ? r.json() : null)
            .then((body: { freeListening?: boolean } | null) => {
                if (body?.freeListening) {
                    this.freeListening = true;
                    this.pinAuthRequired = false;
                    this.rdioScannerService.reconnectWebsocket();
                } else {
                    this.freeListening = false;
                    this.pinAuthRequired = true;
                }
            })
            .catch(() => {
                this.freeListening = false;
                this.pinAuthRequired = true;
            });
    }

}
