import {PLUGIN_ID} from './constants';

function basePath(): string {
    // @ts-ignore
    return (window.basename || '') as string;
}

function mmToken(): string | null {
    try {
        return window.localStorage.getItem('MMTOKEN');
    } catch {
        return null;
    }
}

export function pluginBase(): string {
    return `${basePath()}/plugins/${PLUGIN_ID}`;
}

export function mmApiBase(): string {
    return `${basePath()}/api/v4`;
}

export async function apiGet(path: string): Promise<any> {
    const res = await fetch(`${pluginBase()}${path}`, {
        method: 'GET',
        credentials: 'same-origin',
    });
    const json = await res.json().catch(() => ({}));
    if (!res.ok) {
        throw new Error(json?.error || `HTTP ${res.status}`);
    }
    return json;
}

export async function apiPost(path: string, body: any): Promise<any> {
    const res = await fetch(`${pluginBase()}${path}`, {
        method: 'POST',
        credentials: 'same-origin',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify(body),
    });
    const json = await res.json().catch(() => ({}));
    if (!res.ok) {
        throw new Error(json?.error || `HTTP ${res.status}`);
    }
    return json;
}

export async function uploadFilesToMattermost(channelId: string, files: FileList): Promise<string[]> {
    const token = mmToken();
    if (!token) {
        throw new Error('MMTOKEN не найден в localStorage');
    }

    const out: string[] = [];
    for (let i = 0; i < files.length; i++) {
        const f = files[i];
        const form = new FormData();
        form.append('files', f);

        const res = await fetch(`${mmApiBase()}/files?channel_id=${encodeURIComponent(channelId)}`, {
            method: 'POST',
            credentials: 'same-origin',
            headers: {Authorization: `Bearer ${token}`},
            body: form,
        });

        const json = await res.json().catch(() => ({}));
        if (!res.ok) {
            throw new Error(json?.message || json?.error || `MM upload HTTP ${res.status}`);
        }

        for (const fi of json?.file_infos || []) {
            if (fi?.id) out.push(fi.id);
        }
    }
    return out;
}
