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

import { ChangeDetectorRef, Component, OnDestroy, OnInit, ChangeDetectionStrategy } from '@angular/core';
import { CdkDragDrop } from '@angular/cdk/drag-drop';
import { MatDialog } from '@angular/material/dialog';
import { Subscription } from 'rxjs';
import {
    RdioScannerAvoidOptions,
    RdioScannerBeepStyle,
    RdioScannerCategory,
    RdioScannerCategoryStatus,
    RdioScannerEvent,
    RdioScannerLivefeedMap,
    RdioScannerSystem,
    RdioScannerTalkgroup,
} from '../rdio-scanner';
import { RdioScannerService } from '../rdio-scanner.service';
import { TagColorService } from '../tag-color.service';
import { FavoritesService, FavoriteItem } from '../favorites.service';
import { PriorityPlayService } from '../priority-play.service';
import { ScanListsService, ScanList, ScanListChannel } from '../scan-lists.service';
import { SystemsVisibilityDialogComponent } from './systems-visibility-dialog.component';
import { ScanListEditDialogComponent, ScanListEditDialogData } from './scan-list-edit-dialog.component';

/**
 * Channels "by group": a talkgroup in several radio groups is listed under
 * each one; talkgroups with none go to "Ungrouped" at the end.
 */
export function groupTalkgroupsByRadioGroup(talkgroups: RdioScannerTalkgroup[]): Array<{ tag: string; talkgroups: RdioScannerTalkgroup[] }> {
    const ungrouped = 'Ungrouped';
    const groups = new Map<string, RdioScannerTalkgroup[]>();
    for (const tg of talkgroups) {
        const names = new Set((tg.groups || []).map(g => `${g}`.trim()).filter(g => g));
        const single = `${(tg as { group?: string }).group ?? ''}`.trim();
        if (names.size === 0 && single) names.add(single);
        if (names.size === 0) names.add(ungrouped);
        for (const name of names) {
            const list = groups.get(name) ?? [];
            if (!list.some(existing => existing.id === tg.id)) list.push(tg);
            groups.set(name, list);
        }
    }
    return Array.from(groups.entries())
        .sort((a, b) => {
            if (a[0] === ungrouped) return 1;
            if (b[0] === ungrouped) return -1;
            return a[0].toLowerCase().localeCompare(b[0].toLowerCase());
        })
        .map(([tag, list]) => ({ tag, talkgroups: list }));
}

export interface ChannelSearchResult {
    system: RdioScannerSystem;
    talkgroup: RdioScannerTalkgroup;
    tag: string;
}

@Component({
    selector: 'rdio-scanner-select',
    styleUrls: [
        '../common.scss',
        './select.component.scss',
    ],
    templateUrl: './select.component.html',
    changeDetection: ChangeDetectionStrategy.Eager,
    standalone: false
})
export class RdioScannerSelectComponent implements OnDestroy, OnInit {
    categories: RdioScannerCategory[] | undefined;

    map: RdioScannerLivefeedMap = {};

    systems: RdioScannerSystem[] | undefined;

    // Layout: master–detail (sidebar systems + detail panel)
    searchQuery = '';
    isSearchFocused = false;
    /** Narrow icon rail when true; full systems list when false. */
    systemsRailCollapsed = false;
    /** Sidebar list: Channels browse, or Scan Lists (includes Favorites). */
    navMode: 'all' | 'scanLists' = 'all';

    toggleSystemsRail(): void {
        this.systemsRailCollapsed = !this.systemsRailCollapsed;
    }

    // Scan Lists — master/detail (same layout language as Channels)
    static readonly FAVORITES_SCAN_LIST_ID = 'favorites';
    scanLists: ScanList[] = [];
    detailScanListId: string | null = null;
    private expandedScanListSystems = new Set<string>();
    private expandedScanListTags = new Set<string>();
    private scanListsSubscription?: Subscription;
    detailSystemId: number | null = null;
    /** Cached tag groups for the detail pane — avoids @for identity thrash. */
    detailTagGroups: Array<{ tag: string; talkgroups: RdioScannerTalkgroup[] }> = [];
    expandedTags: Map<string, boolean> = new Map();
    hiddenSystems: Set<number> = new Set();
    private eventSubscription?: Subscription;
    private favoritesSubscription?: Subscription;
    favoriteItems: FavoriteItem[] = [];

    /** Detail pane cards: by tag (default) or by radio group. */
    groupByGroup = false;

    private static readonly LOCAL_STORAGE_KEY_HIDDEN_SYSTEMS = 'rdio-scanner-hidden-systems';
    private static readonly LOCAL_STORAGE_KEY_GROUP_BY_GROUP = 'tlr-channels-group-by-group';

    constructor(
        private rdioScannerService: RdioScannerService,
        private tagColorService: TagColorService,
        private favoritesService: FavoritesService,
        private priorityPlayService: PriorityPlayService,
        private scanListsService: ScanListsService,
        private cdRef: ChangeDetectorRef,
        private matDialog: MatDialog,
    ) {
        this.eventSubscription = this.rdioScannerService.event.subscribe((event: RdioScannerEvent) => this.eventHandler(event));

        this.favoritesSubscription = this.favoritesService.getFavorites().subscribe(() => {
            this.favoriteItems = this.favoritesService.getFavoriteItems();
            this.syncDetailSystemSelection();
            this.syncDetailScanListSelection();
            this.cdRef.markForCheck();
        });
        this.favoriteItems = this.favoritesService.getFavoriteItems();

        this.scanListsSubscription = this.scanListsService.getLists().subscribe(lists => {
            this.scanLists = lists;
            this.syncDetailScanListSelection();
            this.cdRef.markForCheck();
        });
        this.scanLists = this.scanListsService.getListsSnapshot();
    }

    ngOnInit(): void {
        // Subscribe to tag color updates
        this.tagColorService.getTagColors().subscribe();
        
        // Load hidden systems from localStorage
        this.loadHiddenSystems();
        try {
            this.groupByGroup = window?.localStorage?.getItem(RdioScannerSelectComponent.LOCAL_STORAGE_KEY_GROUP_BY_GROUP) === '1';
        } catch { /* storage unavailable */ }

        // Config/categories/map may have been applied before this instance subscribed.
        this.seedFromRdioService();
    }

    /** Replay current server state from the service so UI is populated without waiting for another WebSocket event. */
    private seedFromRdioService(): void {
        const cfg = this.rdioScannerService.getConfig();
        if (cfg?.systems) {
            this.systems = cfg.systems;
        }
        this.categories = this.rdioScannerService.getCategories();
        this.map = this.rdioScannerService.getLivefeedMap();
        this.syncDetailSystemSelection();
        this.cdRef.markForCheck();
    }

    avoid(options?: RdioScannerAvoidOptions): void {
        if (options?.all == true) {
            this.rdioScannerService.beep(RdioScannerBeepStyle.Activate);

        } else if (options?.all == false) {
            this.rdioScannerService.beep(RdioScannerBeepStyle.Deactivate);

        } else if (options?.system !== undefined && options?.talkgroup !== undefined) {
            this.rdioScannerService.beep(this.map[options.system.id][options.talkgroup.id].active
                ? RdioScannerBeepStyle.Deactivate
                : RdioScannerBeepStyle.Activate
            );

        } else {
            this.rdioScannerService.beep(options?.status ? RdioScannerBeepStyle.Activate : RdioScannerBeepStyle.Deactivate);
        }

        this.rdioScannerService.avoid(options);
    }

    ngOnDestroy(): void {
        this.eventSubscription?.unsubscribe();
        this.favoritesSubscription?.unsubscribe();
        this.scanListsSubscription?.unsubscribe();
    }

    toggle(category: RdioScannerCategory): void {
        if (category.status == RdioScannerCategoryStatus.On)
            this.rdioScannerService.beep(RdioScannerBeepStyle.Deactivate);
        else
            this.rdioScannerService.beep(RdioScannerBeepStyle.Activate);

        this.rdioScannerService.toggleCategory(category);
    }

    clearSearch(): void {
        this.searchQuery = '';
        this.syncDetailSystemSelection();
        this.cdRef.markForCheck();
    }

    onSearchChange(): void {
        this.syncDetailSystemSelection();
        this.cdRef.markForCheck();
    }

    setNavMode(mode: 'all' | 'scanLists'): void {
        if (this.navMode === mode) return;
        this.navMode = mode;
        this.syncDetailSystemSelection();
        this.syncDetailScanListSelection();
        this.cdRef.markForCheck();
    }

    // ── Scan List helpers ──────────────────────────────────────────────────────

    selectDetailScanList(listId: string): void {
        this.detailScanListId = listId;
        this.cdRef.markForCheck();
    }

    /** User-created lists only (Favorites is derived and pinned above the drop list). */
    getUserScanLists(): ScanList[] {
        return this.scanLists.filter(l => !l.isFavoritesSource);
    }

    /** Favorites virtual list + user scan lists for the rail / detail lookup. */
    getScanListsForRail(): ScanList[] {
        return [this.getFavoritesScanList(), ...this.getUserScanLists()];
    }

    getDetailScanList(): ScanList | undefined {
        if (!this.detailScanListId) return undefined;
        return this.getScanListsForRail().find(l => l.id === this.detailScanListId);
    }

    getFavoritesScanList(): ScanList {
        const channels: ScanListChannel[] = [];
        const seen = new Set<string>();

        for (const system of this.getFavoriteSystemsWithFavorites()) {
            for (const group of this.getFavoriteTagGroupsForSystem(system)) {
                for (const tg of group.talkgroups) {
                    const key = `${system.id}:${tg.id}`;
                    if (seen.has(key)) continue;
                    seen.add(key);
                    channels.push({
                        systemId: String(system.id),
                        talkgroupId: String(tg.id),
                        talkgroupDbId: tg.talkgroupId != null ? String(tg.talkgroupId) : undefined,
                        talkgroupLabel: tg.label || '',
                        talkgroupName: tg.name || '',
                        systemLabel: system.label || '',
                        tag: this.tagColorService.resolveTagLabel(tg.tag),
                        isEnabled: true,
                    });
                }
            }
        }

        return {
            id: RdioScannerSelectComponent.FAVORITES_SCAN_LIST_ID,
            name: 'Favorites',
            isFavoritesSource: true,
            channels,
        };
    }

    private syncDetailScanListSelection(): void {
        const lists = this.getScanListsForRail();
        if (lists.length === 0) {
            this.detailScanListId = null;
            return;
        }
        if (
            this.detailScanListId == null ||
            !lists.some(l => l.id === this.detailScanListId)
        ) {
            this.detailScanListId = lists[0].id;
        }
    }

    isScanListSystemExpanded(listId: string, systemId: string): boolean {
        return this.expandedScanListSystems.has(`${listId}:${systemId}`);
    }

    toggleScanListSystem(listId: string, systemId: string): void {
        const key = `${listId}:${systemId}`;
        if (this.expandedScanListSystems.has(key)) {
            this.expandedScanListSystems.delete(key);
        } else {
            this.expandedScanListSystems.add(key);
        }
        this.cdRef.markForCheck();
    }

    isScanListTagExpanded(listId: string, systemId: string, tag: string): boolean {
        return this.expandedScanListTags.has(`${listId}:${systemId}:${tag}`);
    }

    toggleScanListTag(listId: string, systemId: string, tag: string): void {
        const key = `${listId}:${systemId}:${tag}`;
        if (this.expandedScanListTags.has(key)) {
            this.expandedScanListTags.delete(key);
        } else {
            this.expandedScanListTags.add(key);
        }
        this.cdRef.markForCheck();
    }

    getScanListEnabledCount(list: ScanList): number {
        return list.channels.filter(ch => this.isTalkgroupEnabled(+ch.systemId, +ch.talkgroupId)).length;
    }

    getScanListSystems(list: ScanList): { systemId: string; systemLabel: string; channels: ScanListChannel[] }[] {
        const map = new Map<string, { systemId: string; systemLabel: string; channels: ScanListChannel[] }>();
        for (const ch of list.channels) {
            // Normalize id so "12" and 12 never split into two groups.
            const systemId = String(ch.systemId ?? '').trim();
            if (!systemId) continue;

            let systemLabel = (ch.systemLabel || '').trim();
            if (!systemLabel) {
                const sys = this.systems?.find(s => String(s.id) === systemId);
                systemLabel = (sys?.label || '').trim() || `System ${systemId}`;
            }

            const existing = map.get(systemId);
            if (!existing) {
                map.set(systemId, { systemId, systemLabel, channels: [ch] });
            } else {
                existing.channels.push(ch);
                // Prefer a real label if an earlier channel had an empty one.
                if ((!existing.systemLabel || existing.systemLabel.startsWith('System ')) && systemLabel) {
                    existing.systemLabel = systemLabel;
                }
            }
        }
        return Array.from(map.values()).sort((a, b) => a.systemLabel.localeCompare(b.systemLabel));
    }

    getScanListTags(channels: ScanListChannel[]): { tag: string; channels: ScanListChannel[] }[] {
        const map = new Map<string, ScanListChannel[]>();
        for (const ch of channels) {
            const tag = this.tagColorService.resolveTagLabel(ch.tag);
            if (!map.has(tag)) map.set(tag, []);
            map.get(tag)!.push(ch);
        }
        return Array.from(map.entries())
            .sort((a, b) => {
                if (a[0] === 'Untagged') return 1;
                if (b[0] === 'Untagged') return -1;
                return a[0].localeCompare(b[0]);
            })
            .map(([tag, chs]) => ({
                tag,
                channels: chs.sort((a, b) => (a.talkgroupLabel || '').localeCompare(b.talkgroupLabel || '')),
            }));
    }

    trackScanListChannel(_index: number, ch: ScanListChannel): string {
        return `${ch.systemId}:${ch.talkgroupId}`;
    }

    createScanList(): void {
        const name = prompt('New list name:');
        if (name?.trim()) {
            const created = this.scanListsService.createList(name.trim());
            this.detailScanListId = created.id;
            this.cdRef.markForCheck();
        }
    }

    renameScanList(list: ScanList, event?: Event): void {
        event?.stopPropagation();
        event?.preventDefault();
        const name = prompt('Rename list:', list.name);
        if (name?.trim() && name.trim() !== list.name) {
            this.scanListsService.renameList(list.id, name.trim());
        }
    }

    deleteScanList(list: ScanList, event?: Event): void {
        event?.stopPropagation();
        event?.preventDefault();
        if (confirm(`Delete "${list.name}"?`)) {
            this.scanListsService.deleteList(list.id);
        }
    }

    onScanListDrop(event: CdkDragDrop<ScanList[]>): void {
        if (event.previousIndex !== event.currentIndex) {
            this.scanListsService.reorderLists(event.previousIndex, event.currentIndex);
        }
    }

    removeScanListChannel(list: ScanList, ch: ScanListChannel, event: Event): void {
        event.stopPropagation();
        const label = (ch.talkgroupLabel || ch.talkgroupName || `talkgroup ${ch.talkgroupId}`).toString();
        if (list.isFavoritesSource) {
            if (!confirm(`Remove ${label} from Favorites?`)) {
                return;
            }
            const sysId = parseInt(ch.systemId, 10);
            const tgId = parseInt(ch.talkgroupId, 10);
            if (!Number.isNaN(sysId) && !Number.isNaN(tgId)) {
                this.favoritesService.removeFavorite({ type: 'talkgroup', systemId: sysId, talkgroupId: tgId });
            }
            return;
        }
        if (!confirm(`Remove ${label} from "${list.name}"?`)) {
            return;
        }
        this.scanListsService.removeChannel(list.id, ch.systemId, ch.talkgroupId);
    }

    /**
     * Open the channel-picker dialog for editing list contents (mobile parity).
     * All add/remove/rename of scan lists happens in this dialog or via the
     * card actions — Channels-tab buttons no longer modify scan lists.
     */
    editScanListChannels(list: ScanList, event?: Event): void {
        event?.stopPropagation();
        event?.preventDefault();
        if (list.isFavoritesSource) {
            return;
        }
        const data: ScanListEditDialogData = {
            list,
            systems: this.getVisibleSystems(),
        };
        this.matDialog.open(ScanListEditDialogComponent, {
            data,
            width: '720px',
            maxWidth: '95vw',
            panelClass: 'thinline-skin',
            autoFocus: false,
            restoreFocus: true,
        });
    }

    /**
     * Tri-state for the bulk-toggle checkbox on a scan list card.
     *  - all  → every channel in the list is currently scanning
     *  - some → at least one but not all are scanning
     *  - none → nothing in the list is scanning
     */
    getScanListLiveState(list: ScanList): 'all' | 'some' | 'none' {
        if (list.channels.length === 0) return 'none';
        let on = 0;
        for (const ch of list.channels) {
            if (this.isTalkgroupEnabled(+ch.systemId, +ch.talkgroupId)) on++;
        }
        if (on === 0) return 'none';
        if (on === list.channels.length) return 'all';
        return 'some';
    }

    getScanListBulkLabel(list: ScanList): string {
        const s = this.getScanListLiveState(list);
        if (s === 'all') return 'All';
        if (s === 'some') return 'Some';
        return 'None';
    }

    /**
     * Pure bulk toggle (mobile `_toggleAllInList` parity):
     *  - "all on"  → flip every channel in the list OFF
     *  - otherwise → flip every channel in the list ON
     * Channels outside the list are not touched, so this composes additively
     * with manual selections from the Channels tab.
     */
    bulkToggleScanList(list: ScanList, event?: Event): void {
        event?.stopPropagation();
        if (list.channels.length === 0) return;
        const allOn = this.getScanListLiveState(list) === 'all';
        this.rdioScannerService.beep(allOn ? RdioScannerBeepStyle.Deactivate : RdioScannerBeepStyle.Activate);
        if (list.isFavoritesSource) {
            this.rdioScannerService.setLivefeedActiveForChannels(
                list.channels.map(c => ({ systemId: c.systemId, talkgroupId: c.talkgroupId })),
                !allOn,
            );
        } else {
            this.scanListsService.bulkToggleList(list.id, !allOn);
        }
        this.cdRef.markForCheck();
    }

    /**
     * Per-row toggle inside the expanded scan-list view: flip just this one
     * talkgroup's live-feed state, exactly like clicking it on the Channels tab.
     */
    toggleScanListRowEnabled(ch: ScanListChannel, event: Event): void {
        event.stopPropagation();
        const sysId = parseInt(ch.systemId, 10);
        const tgId = parseInt(ch.talkgroupId, 10);
        if (Number.isNaN(sysId) || Number.isNaN(tgId)) return;
        const system = this.systems?.find((s) => s.id === sysId);
        const talkgroup = system?.talkgroups?.find((t) => t.id === tgId);
        if (system && talkgroup) {
            this.avoid({ system, talkgroup });
        }
        this.cdRef.markForCheck();
    }

    selectDetailSystem(systemId: number): void {
        this.detailSystemId = systemId;
        this.refreshDetailTagGroups();
        this.cdRef.markForCheck();
    }

    isSearchActive(): boolean {
        return this.searchQuery.trim().length > 0;
    }

    /** Systems listed in the left navigator rail (not filtered by search). */
    getSystemsForBrowseRail(): RdioScannerSystem[] {
        return this.getVisibleSystems();
    }

    /** @deprecated Use getSystemsForBrowseRail — kept for any external callers. */
    getSystemsForSidebar(): RdioScannerSystem[] {
        return this.getSystemsForBrowseRail();
    }

    getSearchResults(): ChannelSearchResult[] {
        const q = this.searchQuery.trim().toLowerCase();
        if (!q) return [];

        const results: ChannelSearchResult[] = [];
        for (const system of this.getSystemsForBrowseRail()) {
            const talkgroups = system.talkgroups || [];

            for (const talkgroup of talkgroups) {
                const label = (talkgroup.label || '').toLowerCase();
                const name = (talkgroup.name || '').toLowerCase();
                const id = talkgroup.id.toString();
                const systemLabel = (system.label || '').toLowerCase();
                if (label.includes(q) || name.includes(q) || id.includes(q) || systemLabel.includes(q)) {
                    results.push({
                        system,
                        talkgroup,
                        tag: this.tagColorService.resolveTagLabel(talkgroup.tag),
                    });
                }
            }
        }

        results.sort((a, b) => {
            const scoreDiff = this.searchRelevanceScore(b, q) - this.searchRelevanceScore(a, q);
            if (scoreDiff !== 0) return scoreDiff;
            const systemCmp = (a.system.label || '').localeCompare(b.system.label || '');
            if (systemCmp !== 0) return systemCmp;
            return (a.talkgroup.label || '').localeCompare(b.talkgroup.label || '');
        });

        return results;
    }

    trackBySearchResult(_index: number, hit: ChannelSearchResult): string {
        return `${hit.system.id}-${hit.talkgroup.id}`;
    }

    openSystemFromSearch(systemId: number, event?: Event): void {
        event?.stopPropagation();
        event?.preventDefault();
        this.searchQuery = '';
        this.detailSystemId = systemId;
        this.refreshDetailTagGroups();
        this.cdRef.markForCheck();
    }

    private searchRelevanceScore(hit: ChannelSearchResult, q: string): number {
        const label = (hit.talkgroup.label || '').toLowerCase();
        const name = (hit.talkgroup.name || '').toLowerCase();
        if (label === q) return 100;
        if (label.startsWith(q)) return 80;
        if (label.includes(q)) return 60;
        if (name.includes(q)) return 40;
        if (hit.talkgroup.id.toString() === q) return 30;
        if ((hit.system.label || '').toLowerCase().includes(q)) return 20;
        return 10;
    }

    getDetailSystem(): RdioScannerSystem | undefined {
        if (this.detailSystemId == null || !this.systems) return undefined;
        return this.systems.find(s => s.id === this.detailSystemId);
    }

    private syncDetailSystemSelection(): void {
        const list = this.getSystemsForBrowseRail();
        if (list.length === 0) {
            this.detailSystemId = null;
            this.detailTagGroups = [];
            return;
        }
        if (this.detailSystemId == null || !list.some(s => s.id === this.detailSystemId)) {
            this.detailSystemId = list[0].id;
        }
        this.refreshDetailTagGroups();
    }

    getVisibleSystems(): RdioScannerSystem[] {
        if (!this.systems) return [];
        return this.systems.filter(system => !this.hiddenSystems.has(system.id));
    }

    getFilteredTalkgroups(system: RdioScannerSystem): RdioScannerTalkgroup[] {
        if (!this.searchQuery) return system.talkgroups || [];
        
        const query = this.searchQuery.toLowerCase();
        return (system.talkgroups || []).filter(tg => {
            const label = (tg.label || '').toLowerCase();
            const name = (tg.name || '').toLowerCase();
            const id = tg.id.toString();
            return label.includes(query) || name.includes(query) || id.includes(query);
        });
    }

    /** Talkgroups shown in the Channels detail pane for a system. */
    getTalkgroupsInSystemView(system: RdioScannerSystem): RdioScannerTalkgroup[] {
        return this.getFilteredTalkgroups(system);
    }

    getSystemViewTotalCount(system: RdioScannerSystem): number {
        return this.getFilteredTalkgroups(system).length;
    }

    getFavoriteTalkgroupsCount(system: RdioScannerSystem): number {
        // Return count of favorited talkgroups in this system
        return this.favoriteItems
            .filter(f => f.type === 'talkgroup' && f.systemId === system.id && f.talkgroupId !== undefined)
            .length;
    }

    groupTalkgroupsByTag(system: RdioScannerSystem): Array<{tag: string, talkgroups: RdioScannerTalkgroup[]}> {
        const filtered = this.getFilteredTalkgroups(system);
        const groups: Map<string, RdioScannerTalkgroup[]> = new Map();
        
        filtered.forEach(tg => {
            const tag = this.tagColorService.resolveTagLabel(tg.tag);
            if (!groups.has(tag)) {
                groups.set(tag, []);
            }
            const list = groups.get(tag)!;
            // Deduplicate talkgroups that appear under both LED and label forms.
            if (!list.some(existing => existing.id === tg.id)) {
                list.push(tg);
            }
        });

        // Sort tags alphabetically, keeping 'Untagged' last
        const sorted = Array.from(groups.entries()).sort((a, b) => {
            if (a[0] === 'Untagged') return 1;
            if (b[0] === 'Untagged') return -1;
            return a[0].localeCompare(b[0]);
        });

        return sorted.map(([tag, talkgroups]) => ({ tag, talkgroups }));
    }

    private refreshDetailTagGroups(): void {
        const system = this.getDetailSystem();
        if (!system) {
            this.detailTagGroups = [];
            return;
        }
        this.detailTagGroups = this.groupByGroup
            ? groupTalkgroupsByRadioGroup(this.getFilteredTalkgroups(system))
            : this.groupTalkgroupsByTag(system);
    }

    toggleGroupByGroup(): void {
        this.groupByGroup = !this.groupByGroup;
        try {
            window?.localStorage?.setItem(RdioScannerSelectComponent.LOCAL_STORAGE_KEY_GROUP_BY_GROUP, this.groupByGroup ? '1' : '0');
        } catch { /* storage unavailable */ }
        this.refreshDetailTagGroups();
        this.cdRef.markForCheck();
    }

    /** Expansion key for a detail card, kept apart for tag and group views. */
    cardKey(name: string): string {
        return this.groupByGroup ? `group:${name}` : name;
    }

    isTagExpanded(systemId: number, tag: string): boolean {
        const key = `${systemId}-${tag}`;
        return this.expandedTags.get(key) || false;
    }

    toggleTag(systemId: number, tag: string, event?: Event): void {
        // Bail out if the click originated inside an interactive control
        // (favorite-toggle, mini-button, toggle-badge, etc.) — those have
        // their own handlers and must not be hijacked by the row toggle.
        if (this.clickOriginatedInsideInteractive(event)) return;

        const key = `${systemId}-${tag}`;

        const current = this.expandedTags.get(key) || false;
        this.expandedTags.set(key, !current);
        this.cdRef.markForCheck();
    }

    isTalkgroupEnabled(systemId: number, talkgroupId: number): boolean {
        return !!(this.map[systemId] && this.map[systemId][talkgroupId] && this.map[systemId][talkgroupId].active);
    }

    getPriorityLevel(systemId: number, talkgroupId: number): number {
        return this.priorityPlayService.getLevel(systemId, talkgroupId);
    }

    priorityLevelLabel(systemId: number, talkgroupId: number): string {
        return this.priorityPlayService.levelLabel(this.priorityPlayService.getLevel(systemId, talkgroupId));
    }

    priorityPlayTooltip(systemId: number, talkgroupId: number): string {
        const label = this.priorityLevelLabel(systemId, talkgroupId);
        if (!label) {
            return 'Priority Play — tap for Standard, then P1–P3';
        }
        return `Priority ${label} — tap to change (${label === 'P3' ? 'off' : 'next level'})`;
    }

    cyclePriorityTalkgroup(systemId: number, talkgroupId: number, event: Event): void {
        event.stopPropagation();
        this.priorityPlayService.cycle(systemId, talkgroupId);
        this.cdRef.markForCheck();
    }

    toggleTalkgroup(systemId: number, talkgroupId: number, event?: Event): void {
        // Same guard as `toggleTag` — don't fire when the user actually
        // clicked the row's favorite-toggle button.
        if (this.clickOriginatedInsideInteractive(event)) return;

        const system = this.systems?.find(s => s.id === systemId);
        const talkgroup = system?.talkgroups?.find(tg => tg.id === talkgroupId);

        if (system && talkgroup) {
            this.avoid({ system, talkgroup });
        }
    }

    /**
     * Returns true when the DOM event was triggered from inside a control
     * that lives within a row (favorite button, mini Enable/Disable button,
     * toggle badge, etc.). Used by the row-level click handlers so that
     * clicking a nested control doesn't *also* fire the row's own action.
     */
    private clickOriginatedInsideInteractive(event?: Event): boolean {
        if (!event) return false;
        const target = event.target as HTMLElement | null;
        if (!target || typeof target.closest !== 'function') return false;
        return !!target.closest('.favorite-toggle, .mini-button, .toggle-badge, button');
    }

    toggleSystemTalkgroups(system: RdioScannerSystem, event: Event): void {
        event.stopPropagation();
        const inView = this.getTalkgroupsInSystemView(system);
        const allEnabled = inView.length > 0 && inView.every(tg => this.isTalkgroupEnabled(system.id, tg.id));
        this.avoid({ system, status: !allEnabled });
    }

    setSystemTalkgroupsStatus(system: RdioScannerSystem, status: boolean, event: Event): void {
        event.stopPropagation();
        this.applySystemStatus(system, status);
    }

    setFavoriteSystemTalkgroupsStatus(system: RdioScannerSystem, status: boolean, event: Event): void {
        event.stopPropagation();
        // Only enable/disable favorited talkgroups in this system
        const favoriteTalkgroups = this.favoriteItems
            .filter(f => f.type === 'talkgroup' && f.systemId === system.id && f.talkgroupId !== undefined)
            .map(f => f.talkgroupId!);
        
        (system.talkgroups || []).forEach(tg => {
            if (favoriteTalkgroups.includes(tg.id)) {
                this.avoid({ system, talkgroup: tg, status });
            }
        });
    }

    toggleTagTalkgroups(systemId: number, tag: string, talkgroups: RdioScannerTalkgroup[], event: Event): void {
        event.stopPropagation();
        const system = this.systems?.find(s => s.id === systemId);
        if (!system) return;
        
        const allEnabled = talkgroups.every(tg => this.isTalkgroupEnabled(systemId, tg.id));
        
        talkgroups.forEach(tg => {
            this.avoid({ system, talkgroup: tg, status: !allEnabled });
        });
    }

    setTagTalkgroupsStatus(systemId: number, tag: string, talkgroups: RdioScannerTalkgroup[], status: boolean, event: Event): void {
        event.stopPropagation();
        this.applyTagStatus(systemId, tag, talkgroups, status);
    }

    /** Union of talkgroups covered by any system / tag / talkgroup favorite (for bulk on/off). */
    private getFavoriteTalkgroupKeys(): Array<{ systemId: number; tgId: number }> {
        const pairs = new Map<string, { systemId: number; tgId: number }>();
        if (!this.systems?.length) return [];
        for (const fav of this.favoriteItems) {
            if (fav.systemId === undefined) continue;
            const system = this.systems.find(s => s.id === fav.systemId);
            if (!system) continue;
            if (fav.type === 'system') {
                (system.talkgroups || []).forEach(tg => {
                    pairs.set(`${system.id}-${tg.id}`, { systemId: system.id, tgId: tg.id });
                });
            } else if (fav.type === 'tag' && fav.tag) {
                (system.talkgroups || [])
                    .filter(tg => this.talkgroupMatchesTag(tg, fav.tag!))
                    .forEach(tg => {
                        pairs.set(`${system.id}-${tg.id}`, { systemId: system.id, tgId: tg.id });
                    });
            } else if (fav.type === 'talkgroup' && fav.talkgroupId !== undefined) {
                pairs.set(`${system.id}-${fav.talkgroupId}`, { systemId: system.id, tgId: fav.talkgroupId });
            }
        }
        return Array.from(pairs.values());
    }

    areAllFavoritesEnabled(): boolean {
        const keys = this.getFavoriteTalkgroupKeys();
        if (keys.length === 0) return false;
        return keys.every(({ systemId, tgId }) => this.isTalkgroupEnabled(systemId, tgId));
    }

    toggleFavoritesBulk(event: Event): void {
        event.stopPropagation();
        if (this.areAllFavoritesEnabled()) {
            this.applyFavoritesStatus(false);
        } else {
            this.applyFavoritesStatus(true);
        }
    }

    isAllEnabled(): boolean {
        if (!this.systems) return false;
        const visibleSystems = this.getVisibleSystems();
        if (visibleSystems.length === 0) return false;
        
        let total = 0;
        let enabled = 0;
        
        visibleSystems.forEach(system => {
            (system.talkgroups || []).forEach(tg => {
                total++;
                if (this.isTalkgroupEnabled(system.id, tg.id)) {
                    enabled++;
                }
            });
        });
        
        return total > 0 && enabled === total;
    }

    isPartiallyEnabled(): boolean {
        if (!this.systems) return false;
        const visibleSystems = this.getVisibleSystems();
        if (visibleSystems.length === 0) return false;
        
        let total = 0;
        let enabled = 0;
        
        visibleSystems.forEach(system => {
            (system.talkgroups || []).forEach(tg => {
                total++;
                if (this.isTalkgroupEnabled(system.id, tg.id)) {
                    enabled++;
                }
            });
        });
        
        return enabled > 0 && enabled < total;
    }

    toggleAllTalkgroups(): void {
        const allEnabled = this.isAllEnabled();
        const visibleSystems = this.getVisibleSystems();
        
        // Only toggle visible systems, not hidden ones
        visibleSystems.forEach(system => {
            this.avoid({ system, status: !allEnabled });
        });
    }

    getEnabledCount(): number {
        if (!this.systems) return 0;
        const visibleSystems = this.getVisibleSystems();
        let count = 0;
        
        visibleSystems.forEach(system => {
            (system.talkgroups || []).forEach(tg => {
                if (this.isTalkgroupEnabled(system.id, tg.id)) {
                    count++;
                }
            });
        });
        
        return count;
    }

    getTotalCount(): number {
        if (!this.systems) return 0;
        const visibleSystems = this.getVisibleSystems();
        let count = 0;
        
        visibleSystems.forEach(system => {
            count += (system.talkgroups || []).length;
        });
        
        return count;
    }

    getEnabledCountInSystem(system: RdioScannerSystem): number {
        const filtered = this.getTalkgroupsInSystemView(system);
        return filtered.filter(tg => this.isTalkgroupEnabled(system.id, tg.id)).length;
    }

    isAllEnabledInSystem(system: RdioScannerSystem): boolean {
        const filtered = this.getTalkgroupsInSystemView(system);
        if (filtered.length === 0) return false;
        return filtered.every(tg => this.isTalkgroupEnabled(system.id, tg.id));
    }

    isSomeEnabledInSystem(system: RdioScannerSystem): boolean {
        const filtered = this.getTalkgroupsInSystemView(system);
        const enabled = filtered.filter(tg => this.isTalkgroupEnabled(system.id, tg.id)).length;
        return enabled > 0 && enabled < filtered.length;
    }

    isAllEnabledInTag(systemId: number, tag: string, talkgroups?: RdioScannerTalkgroup[]): boolean {
        const list = talkgroups ?? this.getTalkgroupsForTag(systemId, tag);
        if (list.length === 0) return false;
        return list.every(tg => this.isTalkgroupEnabled(systemId, tg.id));
    }

    isSomeEnabledInTag(systemId: number, tag: string, talkgroups?: RdioScannerTalkgroup[]): boolean {
        const list = talkgroups ?? this.getTalkgroupsForTag(systemId, tag);
        if (list.length === 0) return false;
        const enabled = list.filter(tg => this.isTalkgroupEnabled(systemId, tg.id)).length;
        return enabled > 0 && enabled < list.length;
    }

    private getTalkgroupsForTag(systemId: number, tag: string): RdioScannerTalkgroup[] {
        const system = this.systems?.find(s => s.id === systemId);
        if (!system) return [];
        const resolved = this.tagColorService.resolveTagLabel(tag);
        return this.groupTalkgroupsByTag(system).find(tg => tg.tag === resolved)?.talkgroups ?? [];
    }

    /** Match talkgroups whose raw tag resolves to the same canonical label. */
    private talkgroupMatchesTag(tg: RdioScannerTalkgroup, tag: string): boolean {
        return this.tagColorService.resolveTagLabel(tg.tag) === this.tagColorService.resolveTagLabel(tag);
    }

    getSystemStatusIcon(system: RdioScannerSystem): string {
        if (this.isAllEnabledInSystem(system)) return 'check_circle';
        if (this.isSomeEnabledInSystem(system)) return 'remove_circle';
        return 'circle_outlined';
    }

    getSystemStatusClass(system: RdioScannerSystem): string {
        if (this.isAllEnabledInSystem(system)) return 'status-enabled';
        if (this.isSomeEnabledInSystem(system)) return 'status-partial';
        return 'status-disabled';
    }

    tagState(systemId: number, tag: string, talkgroups?: RdioScannerTalkgroup[]): 'all' | 'some' | 'none' {
        if (this.isAllEnabledInTag(systemId, tag, talkgroups)) return 'all';
        return this.isSomeEnabledInTag(systemId, tag, talkgroups) ? 'some' : 'none';
    }

    systemState(system: RdioScannerSystem): 'all' | 'some' | 'none' {
        if (this.isAllEnabledInSystem(system)) return 'all';
        return this.isSomeEnabledInSystem(system) ? 'some' : 'none';
    }

    getEnabledCountInTag(systemId: number, talkgroups: RdioScannerTalkgroup[]): number {
        return talkgroups.filter(tg => this.isTalkgroupEnabled(systemId, tg.id)).length;
    }

    /** Percent of the system's in-view talkgroups that are on, for the rail meter. */
    systemPercent(system: RdioScannerSystem): number {
        const total = this.getSystemViewTotalCount(system);
        return total > 0 ? (this.getEnabledCountInSystem(system) / total) * 100 : 0;
    }

    enabledPercent(): number {
        const total = this.getTotalCount();
        return total > 0 ? (this.getEnabledCount() / total) * 100 : 0;
    }

    /** Space-to-activate for focusable rows; leaves Space alone for nested buttons. */
    rowSpace(event: Event): boolean {
        if (event.target !== event.currentTarget) return false;
        event.preventDefault();
        return true;
    }

    ariaChecked(state: 'all' | 'some' | 'none'): 'true' | 'false' | 'mixed' {
        return state === 'all' ? 'true' : state === 'some' ? 'mixed' : 'false';
    }

    switchTooltip(state: 'all' | 'some' | 'none'): string {
        if (state === 'all') return 'All on — click to turn off';
        if (state === 'some') return 'Some on — click to turn all on';
        return 'All off — click to turn on';
    }

    getTagStatusIcon(systemId: number, tag: string, talkgroups?: RdioScannerTalkgroup[]): string {
        if (this.isAllEnabledInTag(systemId, tag, talkgroups)) return 'check_circle';
        if (this.isSomeEnabledInTag(systemId, tag, talkgroups)) return 'remove_circle';
        return 'circle_outlined';
    }

    getTagStatusClass(systemId: number, tag: string, talkgroups?: RdioScannerTalkgroup[]): string {
        if (this.isAllEnabledInTag(systemId, tag, talkgroups)) return 'status-enabled';
        if (this.isSomeEnabledInTag(systemId, tag, talkgroups)) return 'status-partial';
        return 'status-disabled';
    }

    getTagIcon(tag: string): string {
        const tagNum = this.parseTag(tag);
        switch (tagNum) {
            case 1: return 'local_fire_department'; // Fire
            case 2: return 'local_police'; // Law
            case 3: return 'build'; // Public Works
            case 4: return 'medical_services'; // EMS
            case 5: return 'radio'; // TAC
            case 6: return 'security'; // Corrections
            default: return 'radio';
        }
    }

    getTagColor(tag: string): string {
        return this.tagColorService.getTagColor(tag);
    }

    private parseTag(tag: string): number | null {
        if (!tag) return null;
        const num = parseInt(tag);
        if (!isNaN(num)) return num;
        const lower = tag.toLowerCase();
        if (lower.includes('fire')) return 1;
        if (lower.includes('law') || lower.includes('police')) return 2;
        if (lower.includes('public works') || lower.includes('works')) return 3;
        if (lower.includes('ems') || lower.includes('medical')) return 4;
        if (lower.includes('tac')) return 5;
        if (lower.includes('jail') || lower.includes('correction')) return 6;
        return null;
    }

    isFavorite(systemId: number, talkgroupId: number): boolean {
        return this.favoritesService.isTalkgroupFavorite(systemId, talkgroupId);
    }

    isSystemFavorite(systemId: number): boolean {
        return this.favoritesService.isSystemFavorite(systemId);
    }

    isTagFavorite(systemId: number, tag: string): boolean {
        return this.favoritesService.isTagFavorite(systemId, tag);
    }

    toggleFavoriteSystem(systemId: number, event: Event): void {
        event.stopPropagation();
        event.preventDefault();
        const system = this.systems?.find(s => s.id === systemId);
        if (!system) return;

        if (this.favoritesService.isSystemFavorite(systemId)) {
            // Remove system and ALL its tags and talkgroups
            const itemsToRemove: FavoriteItem[] = [{ type: 'system', systemId }];
            
            // Collect all tags in this system
            const tagSet = new Set<string>();
            (system.talkgroups || []).forEach(tg => {
                const tag = this.tagColorService.resolveTagLabel(tg.tag);
                if (!tagSet.has(tag)) {
                    tagSet.add(tag);
                    itemsToRemove.push({ type: 'tag', systemId, tag });
                }
            });
            
            // Collect all talkgroups in this system
            (system.talkgroups || []).forEach(tg => {
                itemsToRemove.push({ type: 'talkgroup', systemId, talkgroupId: tg.id });
            });
            
            this.favoritesService.removeFavorites(itemsToRemove);
        } else {
            // Add system and ALL its tags and talkgroups
            const itemsToAdd: FavoriteItem[] = [{ type: 'system', systemId }];
            
            // Collect all tags in this system
            const tagSet = new Set<string>();
            (system.talkgroups || []).forEach(tg => {
                const tag = this.tagColorService.resolveTagLabel(tg.tag);
                if (!tagSet.has(tag)) {
                    tagSet.add(tag);
                    itemsToAdd.push({ type: 'tag', systemId, tag });
                }
                itemsToAdd.push({ type: 'talkgroup', systemId, talkgroupId: tg.id });
            });
            
            this.favoritesService.addFavorites(itemsToAdd);
        }
    }

    toggleFavoriteTag(systemId: number, tag: string, event: Event): void {
        event.stopPropagation();
        event.preventDefault();
        const system = this.systems?.find(s => s.id === systemId);
        if (!system) return;

        const tagTalkgroups = (system.talkgroups || []).filter(tg => this.talkgroupMatchesTag(tg, tag));

        if (this.favoritesService.isTagFavorite(systemId, tag)) {
            // Remove tag and ALL its talkgroups
            const itemsToRemove: FavoriteItem[] = [{ type: 'tag', systemId, tag }];
            
            // Collect all talkgroups in this tag
            tagTalkgroups.forEach(tg => {
                itemsToRemove.push({ type: 'talkgroup', systemId, talkgroupId: tg.id });
            });
            
            this.favoritesService.removeFavorites(itemsToRemove);
            
            // Check if system should be removed (no other favorites in system)
            const hasOtherFavorites = this.hasOtherFavoritesInSystem(systemId, tag);
            if (!hasOtherFavorites && this.favoritesService.isSystemFavorite(systemId)) {
                this.favoritesService.removeFavorite({ type: 'system', systemId });
            }
        } else {
            // Add tag and ALL its talkgroups
            const itemsToAdd: FavoriteItem[] = [{ type: 'tag', systemId, tag }];
            
            // Add all talkgroups in this tag
            tagTalkgroups.forEach(tg => {
                itemsToAdd.push({ type: 'talkgroup', systemId, talkgroupId: tg.id });
            });
            
            // Ensure parent system is also favorited
            if (!this.favoritesService.isSystemFavorite(systemId)) {
                itemsToAdd.push({ type: 'system', systemId });
            }
            
            this.favoritesService.addFavorites(itemsToAdd);
        }
    }

    toggleFavoriteTalkgroup(systemId: number, talkgroupId: number, event: Event): void {
        event.stopPropagation();
        event.preventDefault();
        const system = this.systems?.find(s => s.id === systemId);
        const talkgroup = system?.talkgroups?.find(tg => tg.id === talkgroupId);
        if (!system || !talkgroup) return;

        const tag = this.tagColorService.resolveTagLabel(talkgroup.tag);

        if (this.favoritesService.isTalkgroupFavorite(systemId, talkgroupId)) {
            // Remove only this talkgroup
            this.favoritesService.removeFavorite({ type: 'talkgroup', systemId, talkgroupId });
            
            // Check if tag should be removed (no other talkgroups favorited in this tag)
            const tagTalkgroups = (system.talkgroups || []).filter(tg => this.talkgroupMatchesTag(tg, tag));
            const hasOtherTagFavorites = tagTalkgroups.some(tg => 
                tg.id !== talkgroupId && this.favoritesService.isTalkgroupFavorite(systemId, tg.id)
            );
            
            if (!hasOtherTagFavorites && this.favoritesService.isTagFavorite(systemId, tag)) {
                this.favoritesService.removeFavorite({ type: 'tag', systemId, tag });
            }
            
            // Check if system should be removed (no other favorites in system)
            const hasOtherFavorites = this.hasOtherFavoritesInSystem(systemId);
            if (!hasOtherFavorites && this.favoritesService.isSystemFavorite(systemId)) {
                this.favoritesService.removeFavorite({ type: 'system', systemId });
            }
        } else {
            // Only persist the talkgroup — tag/system favorites mean "all in tag/system"
            // and would expand to every talkgroup on sync and bulk enable/disable.
            this.favoritesService.addFavorite({ type: 'talkgroup', systemId, talkgroupId });
        }
    }

    private hasOtherFavoritesInSystem(systemId: number, excludeTag?: string): boolean {
        const system = this.systems?.find(s => s.id === systemId);
        if (!system) return false;

        // Check all tags in the system (excluding the one being removed)
        const allTags = new Set<string>();
        (system.talkgroups || []).forEach(tg => {
            const tag = tg.tag || 'Untagged';
            if (!excludeTag || tag !== excludeTag) {
                allTags.add(tag);
            }
        });

        // Check if any of these tags are favorited
        for (const tag of allTags) {
            if (this.favoritesService.isTagFavorite(systemId, tag)) {
                return true;
            }
        }

        // Check if there are any favorited talkgroups (excluding those in the excluded tag)
        const favoriteTalkgroups = (system.talkgroups || []).filter(tg => {
            const tag = tg.tag || 'Untagged';
            // Skip talkgroups in the excluded tag
            if (excludeTag && tag === excludeTag) {
                return false;
            }
            return this.favoritesService.isTalkgroupFavorite(systemId, tg.id);
        });

        return favoriteTalkgroups.length > 0;
    }

    getFavoriteItems(): FavoriteItem[] {
        return this.favoriteItems;
    }

    getFavoriteSystems(): RdioScannerSystem[] {
        if (!this.systems) return [];
        const favoriteSystems = this.getFavoriteItems()
            .filter(f => f.type === 'system' && f.systemId !== undefined)
            .map(f => f.systemId!);
        return this.systems.filter(s => favoriteSystems.includes(s.id));
    }

    getFavoriteTags(system: RdioScannerSystem): Array<{tag: string, talkgroups: RdioScannerTalkgroup[]}> {
        const favoriteTags = this.getFavoriteItems()
            .filter(f => f.type === 'tag' && f.systemId === system.id && f.tag)
            .map(f => f.tag!);
        
        const groups: Map<string, RdioScannerTalkgroup[]> = new Map();
        (system.talkgroups || []).forEach(tg => {
            const tag = tg.tag || 'Untagged';
            if (favoriteTags.includes(tag)) {
                if (!groups.has(tag)) {
                    groups.set(tag, []);
                }
                groups.get(tag)!.push(tg);
            }
        });

        return Array.from(groups.entries()).map(([tag, talkgroups]) => ({ tag, talkgroups }));
    }

    getFavoriteTalkgroups(system: RdioScannerSystem): RdioScannerTalkgroup[] {
        const favoriteTalkgroups = this.getFavoriteItems()
            .filter(f => f.type === 'talkgroup' && f.systemId === system.id && f.talkgroupId !== undefined)
            .map(f => f.talkgroupId!);
        
        return (system.talkgroups || []).filter(tg => favoriteTalkgroups.includes(tg.id));
    }

    getFavoriteSystemsWithFavorites(): RdioScannerSystem[] {
        if (!this.systems) return [];
        
        // Get systems that have any favorites (system, tag, or talkgroup favorites)
        const favoriteSystems = new Set<number>();
        
        this.favoriteItems.forEach(fav => {
            if (fav.systemId !== undefined) {
                favoriteSystems.add(fav.systemId);
            }
        });
        
        return this.systems.filter(s => favoriteSystems.has(s.id));
    }

    getFavoriteTagGroupsForSystem(system: RdioScannerSystem): Array<{tag: string, talkgroups: RdioScannerTalkgroup[]}> {
        const groups: Map<string, RdioScannerTalkgroup[]> = new Map();
        const isSystemFavorite = this.favoritesService.isSystemFavorite(system.id);

        const favoriteTags = new Set<string>();
        this.favoriteItems
            .filter(f => f.type === 'tag' && f.systemId === system.id && f.tag)
            .forEach(f => favoriteTags.add(f.tag!));

        const favoriteTalkgroups = new Set<number>();
        this.favoriteItems
            .filter(f => f.type === 'talkgroup' && f.systemId === system.id && f.talkgroupId !== undefined)
            .forEach(f => favoriteTalkgroups.add(f.talkgroupId!));

        const addFavoriteTalkgroup = (tg: RdioScannerTalkgroup): void => {
            const tag = this.tagColorService.resolveTagLabel(tg.tag);
            if (!groups.has(tag)) {
                groups.set(tag, []);
            }
            if (!groups.get(tag)!.some(t => t.id === tg.id)) {
                groups.get(tag)!.push(tg);
            }
        };

        if (isSystemFavorite) {
            const allTags = new Set<string>();
            (system.talkgroups || []).forEach(tg => allTags.add(this.tagColorService.resolveTagLabel(tg.tag)));

            const favoriteTagsResolved = new Set(
                Array.from(favoriteTags).map(t => this.tagColorService.resolveTagLabel(t))
            );
            const allTagsAreFavorited = Array.from(allTags).every(tag => favoriteTagsResolved.has(tag));
            const allTalkgroupsAreFavorited = (system.talkgroups || []).every(tg => favoriteTalkgroups.has(tg.id));

            if (allTagsAreFavorited && allTalkgroupsAreFavorited) {
                this.groupTalkgroupsByTag(system).forEach(({ tag, talkgroups }) => {
                    groups.set(tag, [...talkgroups]);
                });
            } else {
                favoriteTagsResolved.forEach(tag => {
                    const tagTalkgroups = (system.talkgroups || []).filter(tg => this.talkgroupMatchesTag(tg, tag));
                    const favorited = tagTalkgroups.filter(tg => favoriteTalkgroups.has(tg.id));
                    if (favorited.length > 0) {
                        groups.set(tag, favorited);
                    }
                });
                (system.talkgroups || []).forEach(tg => {
                    if (favoriteTalkgroups.has(tg.id)) {
                        addFavoriteTalkgroup(tg);
                    }
                });
            }
        } else {
            const favoriteTagsResolved = new Set(
                Array.from(favoriteTags).map(t => this.tagColorService.resolveTagLabel(t))
            );
            favoriteTagsResolved.forEach(tag => {
                const tagTalkgroups = (system.talkgroups || []).filter(tg => this.talkgroupMatchesTag(tg, tag));
                const favorited = tagTalkgroups.filter(tg => favoriteTalkgroups.has(tg.id));
                if (favorited.length > 0) {
                    groups.set(tag, favorited);
                }
            });
            (system.talkgroups || []).forEach(tg => {
                if (favoriteTalkgroups.has(tg.id)) {
                    addFavoriteTalkgroup(tg);
                }
            });
        }

        const sorted = Array.from(groups.entries()).sort((a, b) => {
            if (a[0] === 'Untagged') return 1;
            if (b[0] === 'Untagged') return -1;
            return a[0].localeCompare(b[0]);
        });

        return sorted.map(([tag, talkgroups]) => ({ tag, talkgroups }));
    }

    showSystemsModal(): void {
        if (!this.systems || this.systems.length === 0) {
            return;
        }

        const dialogRef = this.matDialog.open(SystemsVisibilityDialogComponent, {
            width: '400px',
            data: {
                systems: this.systems.map(s => ({
                    id: s.id,
                    label: s.label,
                    hidden: this.hiddenSystems.has(s.id),
                })),
            },
        });

        dialogRef.afterClosed().subscribe((result?: { systemId: number; hidden: boolean }[]) => {
            if (result) {
                const previouslyHidden = new Set(this.hiddenSystems);
                this.hiddenSystems.clear();
                result.forEach(item => {
                    if (item.hidden) {
                        this.hiddenSystems.add(item.systemId);
                    }
                });

                // Disable all talkgroups in newly-hidden systems
                result.forEach(item => {
                    if (item.hidden && !previouslyHidden.has(item.systemId)) {
                        const system = this.systems?.find(s => s.id === item.systemId);
                        if (system) {
                            this.avoid({ system, status: false });
                        }
                    }
                });

                this.saveHiddenSystems();
                this.syncDetailSystemSelection();
                this.cdRef.markForCheck();
            }
        });
    }

    private loadHiddenSystems(): void {
        try {
            const stored = window?.localStorage?.getItem(RdioScannerSelectComponent.LOCAL_STORAGE_KEY_HIDDEN_SYSTEMS);
            if (stored) {
                const hiddenIds: number[] = JSON.parse(stored);
                this.hiddenSystems = new Set(hiddenIds);
            }
        } catch (error) {
            console.error('Failed to load hidden systems:', error);
        }
    }

    private saveHiddenSystems(): void {
        try {
            const hiddenIds = Array.from(this.hiddenSystems);
            window?.localStorage?.setItem(
                RdioScannerSelectComponent.LOCAL_STORAGE_KEY_HIDDEN_SYSTEMS,
                JSON.stringify(hiddenIds)
            );
        } catch (error) {
            console.error('Failed to save hidden systems:', error);
        }
    }

    private applySystemStatus(system: RdioScannerSystem, status: boolean): void {
        this.avoid({ system, status });
    }

    private applyTagStatus(systemId: number, tag: string, talkgroups: RdioScannerTalkgroup[], status: boolean): void {
        const system = this.systems?.find(s => s.id === systemId);
        if (!system) return;
        talkgroups.forEach(tg => this.avoid({ system, talkgroup: tg, status }));
    }

    private applyFavoritesStatus(status: boolean): void {
        if (!this.systems || this.favoriteItems.length === 0) return;

        const processedSystems = new Set<number>();
        const processedTags = new Set<string>();

        this.favoriteItems.forEach(fav => {
            if (fav.systemId === undefined) {
                return;
            }

            const system = this.systems!.find(s => s.id === fav.systemId);
            if (!system) return;

            if (fav.type === 'system') {
                if (!processedSystems.has(system.id)) {
                    processedSystems.add(system.id);
                    this.applySystemStatus(system, status);
                }
            } else if (fav.type === 'tag' && fav.tag) {
                const tagKey = `${system.id}-${fav.tag}`;
                if (processedTags.has(tagKey)) {
                    return;
                }
                const tagTalkgroups = (system.talkgroups || []).filter(tg => this.talkgroupMatchesTag(tg, fav.tag!));
                if (tagTalkgroups.length > 0) {
                    processedTags.add(tagKey);
                    this.applyTagStatus(system.id, fav.tag, tagTalkgroups, status);
                }
            } else if (fav.type === 'talkgroup' && fav.talkgroupId !== undefined) {
                const talkgroup = (system.talkgroups || []).find(tg => tg.id === fav.talkgroupId);
                if (talkgroup) {
                    this.avoid({ system, talkgroup, status });
                }
            }
        });
    }

    private getTalkgroupTag(systemId: number, talkgroupId: number): string | undefined {
        const system = this.systems?.find(s => s.id === systemId);
        const talkgroup = system?.talkgroups?.find(tg => tg.id === talkgroupId);
        return talkgroup ? this.tagColorService.resolveTagLabel(talkgroup.tag) : undefined;
    }

    private eventHandler(event: RdioScannerEvent): void {
        if (event.config) {
            this.systems = event.config.systems;
            this.syncDetailSystemSelection();
        }
        if (event.categories) this.categories = event.categories;
        if (event.map) this.map = event.map;
    }
}
