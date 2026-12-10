/*
 * Copyright (C) 2025 Thinline Dynamic Solutions
 */

// Every map draws OpenStreetMap tiles through the server's /api/map/tiles proxy.

/** The basemap tile URL template for Leaflet. */
export function basemapTileUrl(cacheBust: string): string {
    return `/api/map/tiles/voyager/{z}/{x}/{y}.png?v=${cacheBust}`;
}

/** The credit line OpenStreetMap asks every map to show. */
export const BASEMAP_ATTRIBUTION = '&copy; <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a> contributors';
