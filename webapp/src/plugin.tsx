import React from 'react';
import VkProxyPage from './vkproxy_page';
import {PLUGIN_ID} from './constants';

export default class Plugin {
    public initialize(registry: any) {
        // ВАЖНО: registerRoute НЕ существует
        if (registry.registerCustomRoute) {
            registry.registerCustomRoute('/vkproxy', VkProxyPage);
        } else if (registry.registerNeedsTeamRoute) {
            // fallback для окружений где custom route может быть отключён
            registry.registerNeedsTeamRoute('/vkproxy', VkProxyPage);
        } else {
            // чтобы не падать молча
            // eslint-disable-next-line no-console
            console.error(`[${PLUGIN_ID}] registry has no registerCustomRoute/registerNeedsTeamRoute`);
        }

        // (опционально) пункт меню для перехода на страницу
        if (registry.registerMainMenuAction) {
            registry.registerMainMenuAction(
                'VK Proxy',
                () => {
                    const base = (window as any).basename || '';
                    // registerCustomRoute даёт путь /plug/:pluginId/...
                    window.location.href = `${base}/plug/${PLUGIN_ID}/vkproxy`;
                },
                undefined,
            );
        }
    }

    public uninitialize() {}
}
