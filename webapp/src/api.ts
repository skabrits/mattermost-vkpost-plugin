import {PLUGIN_ID} from './constants';

function basePath(): string {
    return (window as any).basename || '';
}

function pluginBase(): string {
    return `${basePath()}/plugins/${PLUGIN_ID}`;
}

function getCookie(name: string): string {
    const escaped = name.replace(/([.$?*|{}()[\]\\/+^])/g, '\\$1');
    const m = document.cookie.match(new RegExp(`(?:^|; )${escaped}=([^;]*)`));
    return m ? decodeURIComponent(m[1]) : '';
}

function withCSRF(headers: Headers): Headers {
    const csrf = getCookie('MMCSRF');
    if (csrf) {
        headers.set('X-CSRF-Token', csrf);
    }
    return headers;
}

async function fetchJSON(url: string, init: RequestInit): Promise<any> {
    const headers = new Headers(init.headers || {});
    headers.set('Accept', 'application/json');
    withCSRF(headers);

    const res = await fetch(url, {
        ...init,
        headers,
        credentials: 'include',
    });

    const json = await res.json().catch(() => ({}));
    if (!res.ok) {
        throw new Error(json?.error || json?.message || `HTTP ${res.status}`);
    }
    return json;
}

export async function apiGet(path: string): Promise<any> {
    return fetchJSON(`${pluginBase()}${path}`, {method: 'GET'});
}

export async function apiPost(path: string, body: any): Promise<any> {
    return fetchJSON(`${pluginBase()}${path}`, {
        method: 'POST',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify(body),
    });
}

export async function uploadBlobs(files: FileList | File[]): Promise<any[]> {
    const list = Array.isArray(files) ? files : Array.from(files || []);
    if (list.length === 0) {
        return [];
    }

    const form = new FormData();
    for (const file of list) {
        form.append('files', file);
    }

    const headers = new Headers();
    withCSRF(headers);

    const res = await fetch(`${pluginBase()}/api/v1/blob/upload`, {
        method: 'POST',
        credentials: 'include',
        headers,
        body: form,
    });

    const json = await res.json().catch(() => ({}));
    if (!res.ok) {
        throw new Error(json?.error || json?.message || `HTTP ${res.status}`);
    }
    return Array.isArray(json) ? json : [];
}

export async function deleteBlobs(blobIds: string[]): Promise<void> {
    if (!blobIds || blobIds.length === 0) {
        return;
    }
    await apiPost('/api/v1/blob/delete', {blob_ids: blobIds});
}
