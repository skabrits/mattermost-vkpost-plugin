import {PLUGIN_ID} from './constants';

function basePath(): string {
    // Mattermost может жить не в корне домена
    return (window as any).basename || '';
}

function pluginBase(): string {
    return `${basePath()}/plugins/${PLUGIN_ID}`;
}

function mmApiBase(): string {
    return `${basePath()}/api/v4`;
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
        credentials: 'include', // важно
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

export async function uploadFilesToMattermost(channelId: string, files: FileList): Promise<string[]> {
    if (!channelId) {
        throw new Error('channelId is empty');
    }
    if (!files || files.length === 0) {
        return [];
    }

    const form = new FormData();
    for (let i = 0; i < files.length; i++) {
        form.append('files', files[i]);
    }

    const headers = new Headers();
    withCSRF(headers);

    const res = await fetch(`${mmApiBase()}/files?channel_id=${encodeURIComponent(channelId)}`, {
        method: 'POST',
        credentials: 'include',
        headers, // НЕ ставь Content-Type, браузер сам выставит boundary
        body: form,
    });

    const json = await res.json().catch(() => ({}));
    if (!res.ok) {
        throw new Error(json?.message || json?.error || `MM upload HTTP ${res.status}`);
    }

    const ids: string[] = [];
    for (const fi of json?.file_infos || []) {
        if (fi?.id) ids.push(fi.id);
    }
    return ids;
}
