import React from 'react';
import VkProxyPage from './vkproxy_page';
import {PLUGIN_ID} from './constants';
import {apiGet} from './api';

function vkBadge() {
    return React.createElement(
        'span',
        {
            style: {
                display: 'inline-flex',
                alignItems: 'center',
                justifyContent: 'center',
                width: 22,
                height: 22,
                borderRadius: 11,
                background: '#2787F5',
                color: '#fff',
                fontWeight: 700,
                fontSize: 11,
                letterSpacing: 0.2,
            },
        },
        'VK',
    );
}

export default class Plugin {
    public initialize(registry: any, store: any) {
        if (registry.registerCustomRoute) {
            registry.registerCustomRoute('/vkproxy', (props: any) => <VkProxyPage {...props} store={store}/>);
        } else if (registry.registerNeedsTeamRoute) {
            registry.registerNeedsTeamRoute('/vkproxy', (props: any) => <VkProxyPage {...props} store={store}/>);
        }

        const go = () => {
            const base = (window as any).basename || '';
            window.location.href = `${base}/plug/${PLUGIN_ID}/vkproxy`;
        };

        apiGet('/api/v1/me').then((me) => {
            if (!me?.allowed) {
                return;
            }

            if (registry.registerMainMenuAction) {
                registry.registerMainMenuAction('VK Proxy', go, undefined);
            }

            if (registry.registerChannelHeaderButtonAction) {
                registry.registerChannelHeaderButtonAction(vkBadge(), go, 'VK Proxy');
            }
        }).catch(() => {
            // do not register actions for unauthorized users or when request fails
        });
    }

    public uninitialize() {}
}
