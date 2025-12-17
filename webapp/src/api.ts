import {Client4} from 'mattermost-redux/client';
import {PLUGIN_ID} from './index';

function pluginBase() {
    return `${Client4.getUrl()}/plugins/${PLUGIN_ID}`;
}

export async function apiGet<T>(path: string): Promise<T> {
    const res = await fetch(`${pluginBase()}${path}`, {method: 'GET'});
    const json = await res.json();
    if (!res.ok) {
        throw new Error(json?.error || `HTTP ${res.status}`);
    }
    return json as T;
}

export async function apiPost<T>(path: string, body: any): Promise<T> {
    const res = await fetch(`${pluginBase()}${path}`, {
        method: 'POST',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify(body),
    });
    const json = await res.json();
    if (!res.ok) {
        throw new Error(json?.error || `HTTP ${res.status}`);
    }
    return json as T;
}
