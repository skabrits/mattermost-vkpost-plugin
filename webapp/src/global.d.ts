export {};

declare global {
    interface Window {
        registerPlugin: (id: string, plugin: any) => void;
        basename?: string;
    }
}
