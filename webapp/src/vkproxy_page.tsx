import React, {useEffect, useMemo, useRef, useState} from 'react';

import {apiGet, apiPost, uploadFilesToMattermost} from './api';

type ApiGroup = {
    alias: string;
    group_id: string;
};

type WallPostItem = {
    id: number;
    text: string;
};

type ApiWallAttachment = {
    kind: string;
    attachment: string; // VK attachment string (photo.. / video.. / doc.. / url)
    title?: string;
    thumb_url?: string;
    url?: string;
    size?: number;
};

type WallPostFull = {
    id: number;
    text: string;
    attachments: ApiWallAttachment[];
};

type ApiError = {
    error?: string;
};

const clip = (s: string, n = 140) => {
    const t = (s || '').replace(/\s+/g, ' ').trim();
    return t.length <= n ? t : `${t.slice(0, n)}…`;
};

const getErrorMessage = (e: any) => {
    if (!e) {
        return 'Unknown error';
    }
    if (typeof e === 'string') {
        return e;
    }
    const maybe = (e as ApiError).error;
    if (maybe) {
        return maybe;
    }
    if (e.message) {
        return e.message;
    }
    try {
        return JSON.stringify(e);
    } catch {
        return String(e);
    }
};

const getCurrentChannelId = (): string => {
    const w = window as any;
    const store = w?.mmReduxStore;
    let channel_id;
    try {
        const state = store?.getState?.();
        channel_id = state?.entities?.channels?.currentChannelId || '';
    } catch {
        channel_id = '';
    }

    if (channel_id === '') {
        // normal URL: /plug/.../vkproxy?channel_id=...
        const s = new URLSearchParams(window.location.search);
        const v1 = s.get('channel_id');
        if (v1) return v1;

        // hash URL: #/plug/.../vkproxy?channel_id=...
        const idx = window.location.hash.indexOf('?');
        if (idx !== -1) {
            const hs = new URLSearchParams(window.location.hash.slice(idx + 1));
            const v2 = hs.get('channel_id');
            if (v2) return v2;
        }
        return '';
    }

    return channel_id;
};

const normalizeLinks = (raw: string): string[] => {
    return (raw || '')
        .split(/\r?\n/)
        .map((x) => x.trim())
        .filter((x) => x.length > 0);
};

const prettySize = (bytes?: number) => {
    const b = bytes || 0;
    if (b <= 0) {
        return '';
    }
    const kb = 1024;
    const mb = 1024 * 1024;
    const gb = 1024 * 1024 * 1024;
    if (b >= gb) {
        return `${(b / gb).toFixed(2)} GB`;
    }
    if (b >= mb) {
        return `${(b / mb).toFixed(1)} MB`;
    }
    if (b >= kb) {
        return `${(b / kb).toFixed(0)} KB`;
    }
    return `${b} B`;
};

export default function VkProxyPage() {
    const [groups, setGroups] = useState<ApiGroup[]>([]);
    const [groupAlias, setGroupAlias] = useState<string>('');

    const [posts, setPosts] = useState<WallPostItem[]>([]);
    const [loadingPosts, setLoadingPosts] = useState(false);

    const [selectedPostId, setSelectedPostId] = useState<number | null>(null);
    const [selectedPost, setSelectedPost] = useState<WallPostFull | null>(null);
    const [loadingPost, setLoadingPost] = useState(false);

    const [text, setText] = useState('');
    const [linksRaw, setLinksRaw] = useState('');
    const [newFiles, setNewFiles] = useState<FileList | null>(null);
    const fileInputRef = useRef<HTMLInputElement | null>(null);

    const [keepMap, setKeepMap] = useState<Record<string, boolean>>({});

    const [busy, setBusy] = useState(false);
    const [status, setStatus] = useState<string>('');
    const [error, setError] = useState<string>('');

    const isEdit = selectedPostId !== null;

    const keptAttachments = useMemo(() => {
        if (!selectedPost) {
            return [];
        }
        return selectedPost.attachments
            .filter((a) => keepMap[a.attachment] !== false)
            .map((a) => a.attachment);
    }, [selectedPost, keepMap]);

    const refreshGroups = async () => {
        setError('');
        try {
            const res = await apiGet('/api/v1/groups');
            const arr = (res || []) as ApiGroup[];
            setGroups(arr);
            if (!groupAlias && arr.length > 0) {
                setGroupAlias(arr[0].alias);
            }
        } catch (e) {
            setError(getErrorMessage(e));
        }
    };

    const refreshPosts = async (alias: string) => {
        if (!alias) {
            return;
        }
        setError('');
        setLoadingPosts(true);
        try {
            const res = await apiGet(`/api/v1/wall/list?group_alias=${encodeURIComponent(alias)}&count=30`);
            setPosts((res || []) as WallPostItem[]);
        } catch (e) {
            setError(getErrorMessage(e));
        } finally {
            setLoadingPosts(false);
        }
    };

    const loadPostForEdit = async (alias: string, pid: number) => {
        setError('');
        setLoadingPost(true);
        try {
            const res = await apiGet(
                `/api/v1/wall/get?group_alias=${encodeURIComponent(alias)}&post_id=${encodeURIComponent(String(pid))}`,
            );
            const p = res as WallPostFull;
            setSelectedPost(p);
            setText(p?.text || '');
            setLinksRaw('');
            setNewFiles(null);
            const km: Record<string, boolean> = {};
            (p?.attachments || []).forEach((a) => {
                km[a.attachment] = true;
            });
            setKeepMap(km);
        } catch (e) {
            setError(getErrorMessage(e));
            setSelectedPost(null);
        } finally {
            setLoadingPost(false);
        }
    };

    const resetToNewPost = () => {
        setSelectedPostId(null);
        setSelectedPost(null);
        setText('');
        setLinksRaw('');
        setNewFiles(null);
        if (fileInputRef.current) {
            fileInputRef.current.value = '';
        }
        setKeepMap({});
        setStatus('');
        setError('');
    };

    useEffect(() => {
        refreshGroups();
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, []);

    useEffect(() => {
        // when group changes
        resetToNewPost();
        refreshPosts(groupAlias);
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [groupAlias]);

    useEffect(() => {
        if (selectedPostId !== null && groupAlias) {
            loadPostForEdit(groupAlias, selectedPostId);
        }
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [selectedPostId]);

    const onPickFiles = (files: FileList | null) => {
        setNewFiles(files);
    };

    const toggleKeep = (attachment: string) => {
        setKeepMap((prev) => ({...prev, [attachment]: !(prev[attachment] !== false)}));
    };

    const submit = async () => {
        if (!groupAlias) {
            setError('Select group');
            return;
        }
        if (isEdit && !selectedPost) {
            setError('Post is not loaded yet');
            return;
        }
        setBusy(true);
        setError('');
        setStatus('');

        try {
            const links = normalizeLinks(linksRaw);
            let fileIds: string[] = [];

            if (newFiles && newFiles.length > 0) {
                const channelId = getCurrentChannelId();
                if (!channelId) {
                    throw new Error('currentChannelId is empty (Mattermost UI state). Open this page from inside a channel.');
                }
                const ids = await uploadFilesToMattermost(channelId, newFiles);
                fileIds = ids || [];
            }

            if (!isEdit) {
                const body = {
                    group_alias: groupAlias,
                    text,
                    links,
                    file_ids: fileIds,
                };
                const res = await apiPost('/api/v1/wall/post', body);
                setStatus(`Posted: ${JSON.stringify(res)}`);
                await refreshPosts(groupAlias);
                resetToNewPost();
                return;
            }

            const body = {
                group_alias: groupAlias,
                post_id: selectedPostId,
                text,
                keep_attachments: keptAttachments,
                links,
                file_ids: fileIds,
            };
            const res = await apiPost('/api/v1/wall/edit', body);
            setStatus(`Edited: ${JSON.stringify(res)}`);
            await refreshPosts(groupAlias);
            // reload post preview after edit
            if (selectedPostId !== null) {
                await loadPostForEdit(groupAlias, selectedPostId);
            }
        } catch (e) {
            setError(getErrorMessage(e));
        } finally {
            setBusy(false);
        }
    };

    const theme = useMemo(() => {
        return {
            text: 'var(--center-channel-color, #1f1f1f)',
            bg: 'var(--center-channel-bg, transparent)',
            controlBg: 'rgba(var(--center-channel-color-rgb, 0,0,0), 0.06)',
            border: '1px solid rgba(var(--center-channel-color-rgb, 0,0,0), 0.18)',
            muted: 'rgba(var(--center-channel-color-rgb, 0,0,0), 0.75)',
        };
    }, []);

    const controlStyle: React.CSSProperties = {
        width: '100%',
        padding: '8px 10px',
        borderRadius: 4,
        border: theme.border,
        background: theme.controlBg,
        color: theme.text,
    };


    return (
        <div style={{padding: 16, display: 'flex', gap: 16, alignItems: 'flex-start', color: theme.text, background: theme.bg}}>
            <div style={{width: 360}}>
                <div style={{display: 'flex', alignItems: 'center', gap: 8, marginBottom: 12}}>
                    <strong>VK Groups</strong>
                    <button onClick={refreshGroups} disabled={busy}>
                        ↻
                    </button>
                </div>

                <select
                    value={groupAlias}
                    onChange={(e) => setGroupAlias(e.target.value)}
                    disabled={busy || groups.length === 0}
                    style={{...controlStyle, marginBottom: 16}}
                >
                    {groups.map((g) => (
                        <option key={g.alias} value={g.alias}>
                            {g.alias} ({g.group_id})
                        </option>
                    ))}
                </select>

                <div style={{display: 'flex', alignItems: 'center', gap: 8, marginBottom: 8}}>
                    <strong>Recent posts</strong>
                    <button onClick={() => refreshPosts(groupAlias)} disabled={busy || !groupAlias || (isEdit && !selectedPost)}>
                        ↻
                    </button>
                    <button onClick={resetToNewPost} disabled={busy || !groupAlias || (isEdit && !selectedPost)}>
                        + New
                    </button>
                </div>

                {loadingPosts ? (
                    <div>Loading…</div>
                ) : (
                    <div style={{border: '1px solid rgba(0,0,0,0.15)', borderRadius: 6}}>
                        {posts.map((p) => (
                            <div
                                key={p.id}
                                style={{
                                    padding: 10,
                                    borderTop: '1px solid rgba(0,0,0,0.08)',
                                    background: selectedPostId === p.id ? 'rgba(0,0,0,0.04)' : 'transparent',
                                }}
                            >
                                <div style={{fontSize: 12, opacity: 0.7, marginBottom: 6}}>#{p.id}</div>
                                <div style={{whiteSpace: 'pre-wrap'}}>{clip(p.text || '', 180) || <i>(empty)</i>}</div>
                                <div style={{marginTop: 8, display: 'flex', gap: 8}}>
                                    <button
                                        onClick={() => setSelectedPostId(p.id)}
                                        disabled={busy || !groupAlias || (isEdit && !selectedPost)}
                                        title='Load full post + attachments for editing'
                                    >
                                        Edit
                                    </button>
                                </div>
                            </div>
                        ))}
                        {posts.length === 0 && <div style={{padding: 10, opacity: 0.7}}>No posts</div>}
                    </div>
                )}
            </div>

            <div style={{flex: 1, minWidth: 520}}>
                <div style={{display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 12}}>
                    <strong>{isEdit ? `Edit post #${selectedPostId}` : 'New post'}</strong>
                    {isEdit && (
                        <div style={{display: 'flex', gap: 8}}>
                            <button onClick={() => loadPostForEdit(groupAlias, selectedPostId!)} disabled={busy || loadingPost}>
                                Reload
                            </button>
                            <button onClick={resetToNewPost} disabled={busy}>
                                Exit edit
                            </button>
                        </div>
                    )}
                </div>

                {loadingPost && isEdit && <div style={{marginBottom: 12}}>Loading post…</div>}

                {isEdit && selectedPost && (
                    <div style={{marginBottom: 12, padding: 12, border: '1px solid rgba(0,0,0,0.15)', borderRadius: 6}}>
                        <div style={{fontSize: 12, opacity: 0.7, marginBottom: 8}}>Current attachments (uncheck to remove)</div>
                        {(selectedPost.attachments || []).length === 0 ? (
                            <div style={{opacity: 0.7}}>(no attachments)</div>
                        ) : (
                            <div style={{display: 'flex', flexDirection: 'column', gap: 10}}>
                                {selectedPost.attachments.map((a) => (
                                    <div
                                        key={a.attachment}
                                        style={{
                                            display: 'flex',
                                            gap: 10,
                                            alignItems: 'center',
                                            padding: 8,
                                            border: '1px solid rgba(0,0,0,0.1)',
                                            borderRadius: 6,
                                        }}
                                    >
                                        <input
                                            type='checkbox'
                                            checked={keepMap[a.attachment] !== false}
                                            onChange={() => toggleKeep(a.attachment)}
                                            disabled={busy}
                                        />
                                        <div style={{width: 96, height: 64, display: 'flex', alignItems: 'center'}}>
                                            {a.thumb_url ? (
                                                <img
                                                    src={a.thumb_url}
                                                    alt={a.kind}
                                                    style={{maxWidth: '100%', maxHeight: '100%', borderRadius: 4}}
                                                />
                                            ) : (
                                                <div style={{fontSize: 12, opacity: 0.6}}>{a.kind}</div>
                                            )}
                                        </div>
                                        <div style={{flex: 1, minWidth: 0}}>
                                            <div style={{fontSize: 12, opacity: 0.7}}>{a.kind}</div>
                                            <div style={{whiteSpace: 'pre-wrap'}}>
                                                {a.title ? a.title : a.url ? a.url : a.attachment}
                                            </div>
                                            {a.size ? (
                                                <div style={{fontSize: 12, opacity: 0.6}}>{prettySize(a.size)}</div>
                                            ) : null}
                                        </div>
                                    </div>
                                ))}
                            </div>
                        )}
                    </div>
                )}

                <div style={{marginBottom: 10}}>
                    <div style={{fontSize: 12, color: theme.muted, marginBottom: 6}}>Text</div>
                    <textarea
                        value={text}
                        onChange={(e) => setText(e.target.value)}
                        disabled={busy}
                        rows={8}
                        style={{...controlStyle, resize: 'vertical'}}
                    />
                </div>

                <div style={{marginBottom: 10}}>
                    <div style={{fontSize: 12, color: theme.muted, marginBottom: 6}}>Links (one per line, optional)</div>
                    <textarea
                        value={linksRaw}
                        onChange={(e) => setLinksRaw(e.target.value)}
                        disabled={busy}
                        rows={3}
                        style={{...controlStyle, resize: 'vertical'}}
                        placeholder='https://example.com\nhttps://...'
                    />
                </div>

                <div style={{marginBottom: 10}}>
                    <div style={{fontSize: 12, color: theme.muted, marginBottom: 6}}>Add files (images / videos / docs)</div>
                    <input
                        ref={fileInputRef}
                        type='file'
                        multiple
                        onChange={(e) => onPickFiles(e.target.files)}
                        disabled={busy}
                        style={{display: 'none'}}
                    />
                    <div style={{display: 'flex', gap: 10, alignItems: 'center', marginBottom: 8}}>
                        <button type='button' onClick={() => fileInputRef.current?.click()} disabled={busy}>
                            Choose files
                        </button>
                        <div style={{fontSize: 12, color: theme.muted}}>
                            {newFiles && newFiles.length > 0
                                ? `${newFiles.length} file(s) selected`
                                : 'No files selected'}
                        </div>
                    </div>
                    {newFiles && newFiles.length > 0 && (
                        <div style={{fontSize: 12, opacity: 0.8}}>
                            Selected: {Array.from(newFiles).map((f) => f.name).join(', ')}{' '}
                            <button
                                onClick={() => {
                                    setNewFiles(null);
                                    if (fileInputRef.current) {
                                        fileInputRef.current.value = '';
                                    }
                                }}
                                disabled={busy}
                            >
                                Clear
                            </button>
                        </div>
                    )}
                </div>

                <div style={{display: 'flex', gap: 10, alignItems: 'center'}}>
                    <button onClick={submit} disabled={busy || !groupAlias || (isEdit && !selectedPost)}>
                        {busy ? 'Working…' : isEdit ? 'Save changes' : 'Post'}
                    </button>
                    {status && <div style={{fontSize: 12, opacity: 0.8}}>{status}</div>}
                </div>

                {error && (
                    <div style={{marginTop: 12, color: 'crimson', whiteSpace: 'pre-wrap'}}>
                        {error}
                    </div>
                )}
            </div>
        </div>
    );
}
