import {PluginRegistry} from 'mattermost-webapp/plugins/registry';
import React from 'react';
import VkProxyPage from './vkproxy_page';
import Plugin from './plugin';

const PLUGIN_ID = 'com.example.vkpost'; // поставь ровно тот же id, что в plugin.json

// @ts-ignore
window.registerPlugin(PLUGIN_ID, new Plugin());

export default class Plugin {
    public initialize(registry: PluginRegistry) {
        registry.registerRoute('/vkproxy', VkProxyPage);

        registry.registerChannelHeaderButtonAction(
            <span style={{fontWeight: 700}}>VK</span>,
            () => {
                // @ts-ignore
                window.location.hash = '#/vkproxy';
            },
            'VK Proxy'
        );
    }
}

export {PLUGIN_ID};
