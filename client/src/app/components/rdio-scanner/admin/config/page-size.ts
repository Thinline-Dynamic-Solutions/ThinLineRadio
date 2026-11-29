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

/** Rows per page for the admin list pages; 0 shows everything. */
export const ADMIN_PAGE_SIZE_OPTIONS = [20, 50, 100, 200, 0];

const storageKey = (list: string) => `tlr-admin-page-size-${list}`;

export function loadAdminPageSize(list: string): number {
    try {
        const v = Number(window.localStorage.getItem(storageKey(list)));
        if (ADMIN_PAGE_SIZE_OPTIONS.includes(v) && window.localStorage.getItem(storageKey(list)) !== null) {
            return v;
        }
    } catch { /* storage unavailable */ }
    return ADMIN_PAGE_SIZE_OPTIONS[0];
}

export function saveAdminPageSize(list: string, size: number): void {
    try {
        window.localStorage.setItem(storageKey(list), String(size));
    } catch { /* storage unavailable */ }
}
