import React from 'react';
import VkProxyPage from './vkproxy_page';
import {PLUGIN_ID} from './constants';

function getCurrentChannelId(store: any): string {
    return store?.getState?.()?.entities?.channels?.currentChannelId || '';
}

export default class Plugin {
    public initialize(registry: any, store: any) {
        if (registry.registerCustomRoute) {
            registry.registerCustomRoute('/vkproxy', (props: any) => <VkProxyPage {...props} store={store} />);
        } else if (registry.registerNeedsTeamRoute) {
            registry.registerNeedsTeamRoute('/vkproxy', (props: any) => <VkProxyPage {...props} store={store} />);
        }

        const go = () => {
            const base = (window as any).basename || '';
            const cid = getCurrentChannelId(store);
            const q = cid ? `?channel_id=${encodeURIComponent(cid)}` : '';
            window.location.href = `${base}/plug/${PLUGIN_ID}/vkproxy${q}`;
        };

        if (registry.registerMainMenuAction) {
            registry.registerMainMenuAction('VK Proxy', go, undefined);
        }

        if (registry.registerChannelHeaderButtonAction) {
            registry.registerChannelHeaderButtonAction(
                React.createElement('span', {style: {fontWeight: 700}}, 'VK'),
                go,
                'VK Proxy',
            );
        }
    }

    public uninitialize() {}
}
