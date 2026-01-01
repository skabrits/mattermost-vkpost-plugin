import React, {useEffect, useMemo, useRef, useState} from 'react';

import {apiGet, apiPost, uploadFilesToMattermost} from './api';
import './vkproxy_pages.css';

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
        const att = Array.isArray((selectedPost as any).attachments) ? (selectedPost as any).attachments : [];
        return att
            .filter((a: any) => keepMap[a.attachment] !== false)
            .map((a: any) => a.attachment);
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

    return (
        <div className='vkproxyPage'>
            <div className='vkproxyLeft vkproxyCard'>
                <div className='vkproxyHeader'>
                    <strong>VK Groups</strong>
                    <button className='vkproxyIconButton' onClick={refreshGroups} disabled={busy} title='Refresh groups'>
                        ↻
                    </button>
                </div>

                <select
                    className='vkproxyControl'
                    value={groupAlias}
                    onChange={(e) => setGroupAlias(e.target.value)}
                    disabled={busy || groups.length === 0}
                >
                    {groups.map((g) => (
                        <option key={g.alias} value={g.alias}>
                            {g.alias} ({g.group_id})
                        </option>
                    ))}
                </select>

                <div className='vkproxyHeader vkproxyHeader--sub'>
                    <strong>Recent posts</strong>
                    <div className='vkproxyHeaderActions'>
                        <button
                            className='vkproxyIconButton'
                            onClick={() => refreshPosts(groupAlias)}
                            disabled={busy || !groupAlias || (isEdit && !selectedPost)}
                            title='Refresh posts'
                        >
                            ↻
                        </button>
                        <button
                            className='vkproxyButton vkproxyButton--ghost'
                            onClick={resetToNewPost}
                            disabled={busy || !groupAlias || (isEdit && !selectedPost)}
                            title='Create new post'
                        >
                            + New
                        </button>
                    </div>
                </div>

                {loadingPosts ? (
                    <div className='vkproxyMuted'>Loading…</div>
                ) : (
                    <div className='vkproxyPostsList'>
                        {posts.map((p) => (
                            <div
                                key={p.id}
                                className={`vkproxyPostItem${selectedPostId === p.id ? ' vkproxyPostItem--active' : ''}`}
                            >
                                <div className='vkproxyMeta'>#{p.id}</div>
                                <div className='vkproxyPostText'>
                                    {clip(p.text || '', 180) || <i>(empty)</i>}
                                </div>
                                <div className='vkproxyRow'>
                                    <button
                                        className='vkproxyButton vkproxyButton--ghost'
                                        onClick={() => setSelectedPostId(p.id)}
                                        disabled={busy || !groupAlias || (isEdit && !selectedPost)}
                                        title='Load full post + attachments for editing'
                                    >
                                        Edit
                                    </button>
                                </div>
                            </div>
                        ))}
                        {posts.length === 0 && <div className='vkproxyEmpty'>No posts</div>}
                    </div>
                )}
            </div>

            <div className='vkproxyRight vkproxyCard'>
                <div className='vkproxyHeader'>
                    <strong>{isEdit ? `Edit post #${selectedPostId}` : 'New post'}</strong>
                    {isEdit && (
                        <div className='vkproxyHeaderActions'>
                            <button
                                className='vkproxyButton vkproxyButton--ghost'
                                onClick={() => loadPostForEdit(groupAlias, selectedPostId!)}
                                disabled={busy || loadingPost}
                            >
                                Reload
                            </button>
                            <button className='vkproxyButton vkproxyButton--ghost' onClick={resetToNewPost} disabled={busy}>
                                Exit edit
                            </button>
                        </div>
                    )}
                </div>

                {loadingPost && isEdit && <div className='vkproxyMuted'>Loading post…</div>}

                {isEdit && selectedPost && (
                    <div className='vkproxyPanel'>
                        <div className='vkproxyLabel'>Current attachments (uncheck to remove)</div>
                        {(selectedPost.attachments || []).length === 0 ? (
                            <div className='vkproxyMuted'>(no attachments)</div>
                        ) : (
                            <div className='vkproxyAttachmentList'>
                                {selectedPost.attachments.map((a) => (
                                    <label key={a.attachment} className='vkproxyAttachmentItem'>
                                        <input
                                            className='vkproxyCheckbox'
                                            type='checkbox'
                                            checked={keepMap[a.attachment] !== false}
                                            onChange={() => toggleKeep(a.attachment)}
                                            disabled={busy}
                                        />
                                        <div className='vkproxyThumb'>
                                            {a.thumb_url ? (
                                                <img className='vkproxyThumbImg' src={a.thumb_url} alt={a.kind} />
                                            ) : (
                                                <div className='vkproxyMeta'>{a.kind}</div>
                                            )}
                                        </div>
                                        <div className='vkproxyAttachmentText'>
                                            <div className='vkproxyMeta'>{a.kind}</div>
                                            <div className='vkproxyWrap'>
                                                {a.title ? a.title : a.url ? a.url : a.attachment}
                                            </div>
                                            {a.size ? <div className='vkproxyMeta'>{prettySize(a.size)}</div> : null}
                                        </div>
                                    </label>
                                ))}
                            </div>
                        )}
                    </div>
                )}

                <div className='vkproxyField'>
                    <div className='vkproxyLabel'>Text</div>
                    <textarea
                        className='vkproxyControl vkproxyTextarea'
                        value={text}
                        onChange={(e) => setText(e.target.value)}
                        disabled={busy}
                        rows={8}
                    />
                </div>

                <div className='vkproxyField'>
                    <div className='vkproxyLabel'>Links (one per line, optional)</div>
                    <textarea
                        className='vkproxyControl vkproxyTextarea'
                        value={linksRaw}
                        onChange={(e) => setLinksRaw(e.target.value)}
                        disabled={busy}
                        rows={3}
                        placeholder='https://example.com\nhttps://...'
                    />
                </div>

                <div className='vkproxyField'>
                    <div className='vkproxyLabel'>Add files (images / videos / docs)</div>

                    <input
                        ref={fileInputRef}
                        className='vkproxyFileInput'
                        type='file'
                        multiple
                        onChange={(e) => onPickFiles(e.target.files)}
                        disabled={busy}
                    />

                    <div className='vkproxyFileRow'>
                        <button
                            type='button'
                            className='vkproxyButton vkproxyButton--ghost'
                            onClick={() => fileInputRef.current?.click()}
                            disabled={busy}
                        >
                            Choose files
                        </button>

                        <div className='vkproxyStatus'>
                            {newFiles && newFiles.length > 0 ? `${newFiles.length} file(s) selected` : 'No files selected'}
                        </div>

                        {newFiles && newFiles.length > 0 && (
                            <button
                                type='button'
                                className='vkproxyLinkButton'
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
                        )}
                    </div>

                    {newFiles && newFiles.length > 0 && (
                        <div className='vkproxySmall'>
                            Selected: {Array.from(newFiles).map((f) => f.name).join(', ')}
                        </div>
                    )}
                </div>

                <div className='vkproxyActions'>
                    <button className='vkproxyButton' onClick={submit} disabled={busy || !groupAlias || (isEdit && !selectedPost)}>
                        {busy ? 'Working…' : isEdit ? 'Save changes' : 'Post'}
                    </button>
                    {status && <div className='vkproxyStatus'>{status}</div>}
                </div>

                {error && <div className='vkproxyError'>{error}</div>}
            </div>
        </div>
    );
}
