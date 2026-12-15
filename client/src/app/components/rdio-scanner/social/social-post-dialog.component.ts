/*
 * Copyright (C) 2026 Thinline Dynamic Solutions
 *
 * Licensed under the GNU GPL v3 (or later). See LICENSE.
 */

import { CommonModule } from '@angular/common';
import { HttpHeaders } from '@angular/common/http';
import { ChangeDetectionStrategy, ChangeDetectorRef, Component, Inject, OnDestroy, OnInit } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { MatButtonModule } from '@angular/material/button';
import { MatCheckboxModule } from '@angular/material/checkbox';
import { MAT_DIALOG_DATA, MatDialogModule, MatDialogRef } from '@angular/material/dialog';
import { MatIconModule } from '@angular/material/icon';
import { MatProgressSpinnerModule } from '@angular/material/progress-spinner';
import { DomSanitizer, SafeUrl } from '@angular/platform-browser';
import { SocialPostResult, SocialPostingService, SocialTarget, socialErrorText } from './social.service';

export interface SocialPostDialogData {
    incidentId: number;
    title: string;
    /** Auth for the caller: admin token or the listener's pin. */
    headers: HttpHeaders;
}

/** Post one incident to Facebook pages (and later other platforms). */
@Component({
    selector: 'rdio-scanner-social-post-dialog',
    templateUrl: './social-post-dialog.component.html',
    styleUrls: ['./social-post-dialog.component.scss'],
    changeDetection: ChangeDetectionStrategy.OnPush,
    standalone: true,
    imports: [CommonModule, FormsModule, MatDialogModule, MatButtonModule, MatCheckboxModule, MatIconModule, MatProgressSpinnerModule],
})
export class SocialPostDialogComponent implements OnInit, OnDestroy {
    loading = true;
    posting = false;
    error = '';
    targets: SocialTarget[] = [];
    selected = new Set<number>();
    caption = '';
    /** The caption was typed over; stop following the selected page's template. */
    captionEdited = false;
    graphicUrl: SafeUrl | null = null;
    graphicFailed = false;
    results: SocialPostResult[] | null = null;

    private objectUrl = '';

    constructor(
        @Inject(MAT_DIALOG_DATA) public data: SocialPostDialogData,
        private dialogRef: MatDialogRef<SocialPostDialogComponent>,
        private social: SocialPostingService,
        private sanitizer: DomSanitizer,
        private cdr: ChangeDetectorRef,
    ) {}

    ngOnInit(): void {
        this.social.targets(this.data.headers, this.data.incidentId).subscribe({
            next: (res) => {
                this.targets = res.destinations;
                // Start with the pages this incident's system is routed to and
                // that it hasn't been posted to yet.
                for (const t of this.targets) {
                    if (t.routed && t.lastPost?.status !== 'posted') {
                        this.selected.add(t.id);
                    }
                }
                this.syncCaption();
                this.loading = false;
                this.cdr.markForCheck();
            },
            error: (err) => {
                this.error = socialErrorText(err, 'Could not load the pages to post to.');
                this.loading = false;
                this.cdr.markForCheck();
            },
        });
        this.social.graphic(this.data.headers, this.data.incidentId).subscribe({
            next: (blob) => {
                this.objectUrl = URL.createObjectURL(blob);
                this.graphicUrl = this.sanitizer.bypassSecurityTrustUrl(this.objectUrl);
                this.cdr.markForCheck();
            },
            error: () => {
                this.graphicFailed = true;
                this.cdr.markForCheck();
            },
        });
    }

    ngOnDestroy(): void {
        if (this.objectUrl) {
            URL.revokeObjectURL(this.objectUrl);
        }
    }

    toggle(t: SocialTarget, on: boolean): void {
        if (on) {
            this.selected.add(t.id);
        } else {
            this.selected.delete(t.id);
        }
        this.syncCaption();
    }

    /** Follow the first selected page's caption until the admin edits it. */
    private syncCaption(): void {
        if (this.captionEdited) {
            return;
        }
        const first = this.targets.find((t) => this.selected.has(t.id)) || this.targets[0];
        this.caption = first?.caption || '';
    }

    onCaptionInput(): void {
        this.captionEdited = true;
    }

    resetCaption(): void {
        this.captionEdited = false;
        this.syncCaption();
    }

    get link(): string {
        return this.targets.find((t) => this.selected.has(t.id))?.link || this.targets[0]?.link || '';
    }

    get repostCount(): number {
        return this.targets.filter((t) => this.selected.has(t.id) && t.lastPost?.status === 'posted').length;
    }

    get canPost(): boolean {
        return !this.posting && this.selected.size > 0 && this.caption.trim().length > 0;
    }

    postedAt(t: SocialTarget): string {
        const ms = t.lastPost?.postedAt || t.lastPost?.createdAt || 0;
        return ms ? new Date(ms).toLocaleString([], { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' }) : '';
    }

    post(): void {
        if (!this.canPost) {
            return;
        }
        const ids = this.targets.filter((t) => this.selected.has(t.id)).map((t) => t.id);
        const captions: Record<string, string> = {};
        for (const id of ids) {
            captions[String(id)] = this.caption.trim();
        }
        this.posting = true;
        this.error = '';
        this.social.post(this.data.headers, {
            incidentId: this.data.incidentId,
            destinationIds: ids,
            captions,
            force: this.repostCount > 0,
        }).subscribe({
            next: (res) => {
                this.results = res.results;
                this.posting = false;
                this.cdr.markForCheck();
            },
            error: (err) => {
                this.error = socialErrorText(err, 'Posting failed.');
                this.posting = false;
                this.cdr.markForCheck();
            },
        });
    }

    close(): void {
        this.dialogRef.close(this.results);
    }
}
