import React, {useEffect, useMemo, useRef, useState} from 'react';

import {apiGet, apiPost, deleteBlobs, uploadBlobs} from './api';
import './vkproxy_pages.css';

type ApiGroup = {
    alias: string;
    group_id: string;
};

type MeResponse = {
    allowed: boolean;
    role?: string;
    username?: string;
};

type WallPostItem = {
    id: number;
    text: string;
    date?: number;
    publish_date?: number;
};

type ApiWallAttachment = {
    kind: string;
    attachment: string;
    title?: string;
    thumb_url?: string;
    url?: string;
    size?: number;
};

type WallPostFull = {
    id: number;
    text: string;
    date?: number;
    publish_date?: number;
    attachments: ApiWallAttachment[];
};

type BlobInfo = {
    id: string;
    filename: string;
    mime_type: string;
    size: number;
    created_at: string;
};

type WikiPageLite = {
    page_id: number;
    title: string;
    view_url?: string;
    edited?: number;
    views?: number;
};

type WikiPageFull = WikiPageLite & {
    source?: string;
    html?: string;
};

type TabKey = 'posts' | 'scheduled' | 'wiki';

const clip = (s: string, n = 160) => {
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
    if (e.message) {
        return e.message;
    }
    try {
        return JSON.stringify(e);
    } catch {
        return String(e);
    }
};

const normalizeLinks = (raw: string): string[] => {
    return (raw || '')
        .split(/\r?\n/)
        .map((x) => x.trim())
        .filter(Boolean);
};

const prettySize = (bytes?: number) => {
    const b = bytes || 0;
    if (b <= 0) {
        return '';
    }
    const kb = 1024;
    const mb = 1024 * 1024;
    if (b >= mb) {
        return `${(b / mb).toFixed(1)} MB`;
    }
    if (b >= kb) {
        return `${Math.round(b / kb)} KB`;
    }
    return `${b} B`;
};

const unixToLocalInput = (unix?: number) => {
    if (!unix) {
        return '';
    }
    const d = new Date(unix * 1000);
    const pad = (n: number) => String(n).padStart(2, '0');
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
};

const localInputToISO = (value: string) => {
    if (!value) {
        return '';
    }
    return new Date(value).toISOString();
};

const formatUnix = (unix?: number) => {
    if (!unix) {
        return '';
    }
    return new Date(unix * 1000).toLocaleString();
};

export default function VkProxyPage() {
    const [me, setMe] = useState<MeResponse | null>(null);
    const [groups, setGroups] = useState<ApiGroup[]>([]);
    const [groupAlias, setGroupAlias] = useState('');
    const [tab, setTab] = useState<TabKey>('scheduled');

    const [posts, setPosts] = useState<WallPostItem[]>([]);
    const [scheduledPosts, setScheduledPosts] = useState<WallPostItem[]>([]);
    const [wikiPages, setWikiPages] = useState<WikiPageLite[]>([]);

    const [selectedPostId, setSelectedPostId] = useState<number | null>(null);
    const [selectedPost, setSelectedPost] = useState<WallPostFull | null>(null);
    const [text, setText] = useState('');
    const [linksRaw, setLinksRaw] = useState('');
    const [scheduleAt, setScheduleAt] = useState('');
    const [keepMap, setKeepMap] = useState<Record<string, boolean>>({});
    const [uploadedBlobs, setUploadedBlobs] = useState<BlobInfo[]>([]);
    const uploadedBlobsRef = useRef<BlobInfo[]>([]);
    const [blobBusy, setBlobBusy] = useState(false);
    const fileInputRef = useRef<HTMLInputElement | null>(null);

    const [selectedWikiPageId, setSelectedWikiPageId] = useState<number | null>(null);
    const [wikiTitle, setWikiTitle] = useState('');
    const [wikiSource, setWikiSource] = useState('');
    const [wikiPreview, setWikiPreview] = useState('');

    const [busy, setBusy] = useState(false);
    const [status, setStatus] = useState('');
    const [error, setError] = useState('');

    const keptAttachments = useMemo(() => {
        if (!selectedPost?.attachments) {
            return [] as string[];
        }
        return selectedPost.attachments.filter((a) => keepMap[a.attachment] !== false).map((a) => a.attachment);
    }, [selectedPost, keepMap]);

    const cleanupDraftBlobs = async (ids?: string[]) => {
        const target = ids || uploadedBlobsRef.current.map((b) => b.id);
        if (target.length === 0) {
            return;
        }
        try {
            await deleteBlobs(target);
        } catch {
            // ignore best-effort cleanup failures
        }
    };

    const resetPostEditor = async (withCleanup = true) => {
        if (withCleanup) {
            await cleanupDraftBlobs();
        }
        setSelectedPostId(null);
        setSelectedPost(null);
        setText('');
        setLinksRaw('');
        setScheduleAt('');
        setKeepMap({});
        setUploadedBlobs([]);
        if (fileInputRef.current) {
            fileInputRef.current.value = '';
        }
    };

    const resetWikiEditor = () => {
        setSelectedWikiPageId(null);
        setWikiTitle('');
        setWikiSource('');
        setWikiPreview('');
    };

    const loadMe = async () => {
        const data = await apiGet('/api/v1/me');
        setMe(data as MeResponse);
    };

    const loadGroups = async () => {
        const data = await apiGet('/api/v1/groups');
        const arr = (data || []) as ApiGroup[];
        setGroups(arr);
        if (!groupAlias && arr.length > 0) {
            setGroupAlias(arr[0].alias);
        }
    };

    const loadPosts = async (alias = groupAlias) => {
        if (!alias) {
            return;
        }
        const data = await apiGet(`/api/v1/wall/list?group_alias=${encodeURIComponent(alias)}&count=30`);
        setPosts((data || []) as WallPostItem[]);
    };

    const loadScheduled = async (alias = groupAlias) => {
        if (!alias) {
            return;
        }
        const data = await apiGet(`/api/v1/wall/scheduled?group_alias=${encodeURIComponent(alias)}&count=100`);
        setScheduledPosts((data || []) as WallPostItem[]);
    };

    const loadWikiPages = async (alias = groupAlias) => {
        if (!alias) {
            return;
        }
        const data = await apiGet(`/api/v1/wiki/list?group_alias=${encodeURIComponent(alias)}`);
        setWikiPages((data || []) as WikiPageLite[]);
    };

    const loadPostForEdit = async (alias: string, postId: number) => {
        await resetPostEditor();
        const data = await apiGet(`/api/v1/wall/get?group_alias=${encodeURIComponent(alias)}&post_id=${postId}`);
        const post = data as WallPostFull;
        setSelectedPostId(post.id);
        setSelectedPost(post);
        setText(post.text || '');
        setScheduleAt(unixToLocalInput(post.publish_date));
        const km: Record<string, boolean> = {};
        (post.attachments || []).forEach((a) => {
            km[a.attachment] = true;
        });
        setKeepMap(km);
    };

    const loadWikiPage = async (alias: string, pageId: number) => {
        const data = await apiGet(`/api/v1/wiki/get?group_alias=${encodeURIComponent(alias)}&page_id=${pageId}`);
        const page = data as WikiPageFull;
        setSelectedWikiPageId(page.page_id);
        setWikiTitle(page.title || '');
        setWikiSource(page.source || '');
        setWikiPreview(page.html || '');
    };

    useEffect(() => {
        loadMe().catch((e) => setError(getErrorMessage(e)));
        loadGroups().catch((e) => setError(getErrorMessage(e)));
    }, []);

    useEffect(() => {
        if (!groupAlias) {
            return;
        }
        loadPosts(groupAlias).catch((e) => setError(getErrorMessage(e)));
        loadScheduled(groupAlias).catch((e) => setError(getErrorMessage(e)));
        loadWikiPages(groupAlias).catch((e) => setError(getErrorMessage(e)));
        resetPostEditor(false).catch(() => undefined);
        resetWikiEditor();
    }, [groupAlias]);

    useEffect(() => {
        return () => {
            const ids = uploadedBlobsRef.current.map((b) => b.id);
            if (ids.length > 0) {
                void deleteBlobs(ids).catch(() => undefined);
            }
        };
    }, []);

    useEffect(() => {
        uploadedBlobsRef.current = uploadedBlobs;
    }, [uploadedBlobs]);

    const onFilesPicked = async (files: FileList | null) => {
        if (!files || files.length === 0) {
            return;
        }
        setBlobBusy(true);
        setError('');
        try {
            const created = (await uploadBlobs(files)) as BlobInfo[];
            setUploadedBlobs((prev) => [...prev, ...created]);
        } catch (e) {
            setError(getErrorMessage(e));
        } finally {
            setBlobBusy(false);
            if (fileInputRef.current) {
                fileInputRef.current.value = '';
            }
        }
    };

    const removeBlob = async (blobId: string) => {
        try {
            await deleteBlobs([blobId]);
        } catch {
            // ignore
        }
        setUploadedBlobs((prev) => {
            const next = prev.filter((b) => b.id !== blobId);
            uploadedBlobsRef.current = next;
            return next;
        });
    };

    const submitPost = async () => {
        if (!groupAlias) {
            setError('Выберите группу');
            return;
        }
        if (!text.trim()) {
            setError('Текст поста пустой');
            return;
        }

        setBusy(true);
        setError('');
        setStatus('');
        try {
            const payload: any = {
                group_alias: groupAlias,
                text,
                links: normalizeLinks(linksRaw),
                blob_ids: uploadedBlobs.map((b) => b.id),
                publish_at: localInputToISO(scheduleAt),
            };

            let result;
            if (selectedPostId) {
                payload.post_id = selectedPostId;
                payload.keep_attachments = keptAttachments;
                result = await apiPost('/api/v1/wall/edit', payload);
            } else {
                result = await apiPost('/api/v1/wall/post', payload);
            }

            await cleanupDraftBlobs();
            uploadedBlobsRef.current = [];
            setUploadedBlobs([]);

            await loadPosts(groupAlias);
            await loadScheduled(groupAlias);
            await resetPostEditor(false);

            setStatus(selectedPostId ? `Пост обновлён: ${result?.link || ''}` : `Пост создан: ${result?.link || ''}`);
        } catch (e) {
            setError(getErrorMessage(e));
        } finally {
            setBusy(false);
        }
    };

    const publishNow = async (postId: number) => {
        setBusy(true);
        setError('');
        setStatus('');
        try {
            const result = await apiPost('/api/v1/wall/publish_now', {group_alias: groupAlias, post_id: postId});
            await loadPosts(groupAlias);
            await loadScheduled(groupAlias);
            setStatus(`Опубликовано: ${result?.link || ''}`);
        } catch (e) {
            setError(getErrorMessage(e));
        } finally {
            setBusy(false);
        }
    };

    const deletePost = async (postId: number) => {
        setBusy(true);
        setError('');
        setStatus('');
        try {
            await apiPost('/api/v1/wall/delete', {group_alias: groupAlias, post_id: postId});
            await loadPosts(groupAlias);
            await loadScheduled(groupAlias);
            if (selectedPostId === postId) {
                await resetPostEditor();
            }
            setStatus('Запись удалена');
        } catch (e) {
            setError(getErrorMessage(e));
        } finally {
            setBusy(false);
        }
    };

    const previewWiki = async () => {
        if (!groupAlias) {
            return;
        }
        setBusy(true);
        setError('');
        try {
            const result = await apiPost('/api/v1/wiki/preview', {group_alias: groupAlias, source: wikiSource});
            setWikiPreview(result?.html || '');
        } catch (e) {
            setError(getErrorMessage(e));
        } finally {
            setBusy(false);
        }
    };

    const saveWiki = async () => {
        if (!groupAlias) {
            setError('Выберите группу');
            return;
        }
        if (!wikiSource.trim()) {
            setError('Текст статьи пустой');
            return;
        }
        setBusy(true);
        setError('');
        setStatus('');
        try {
            const result = await apiPost('/api/v1/wiki/save', {
                group_alias: groupAlias,
                page_id: selectedWikiPageId,
                title: wikiTitle,
                source: wikiSource,
            });
            await loadWikiPages(groupAlias);
            if (result?.page_id) {
                await loadWikiPage(groupAlias, result.page_id);
            }
            setStatus(`Статья сохранена${result?.view_url ? `: ${result.view_url}` : ''}`);
        } catch (e) {
            setError(getErrorMessage(e));
        } finally {
            setBusy(false);
        }
    };

    if (me && !me.allowed) {
        return (
            <div className='vkproxyPage'>
                <div className='vkproxyRight vkproxyCard'>
                    <div className='vkproxyDeniedTitle'>Доступ к VK Proxy запрещён</div>
                    <div className='vkproxyMuted'>Вас нет в списке писателей или администраторов плагина.</div>
                </div>
            </div>
        );
    }

    return (
        <div className='vkproxyPage'>
            <div className='vkproxyLeft vkproxyCard'>
                <div className='vkproxyHeader'>
                    <strong>VK Proxy</strong>
                    <div className='vkproxyRole'>{me?.role || ''}</div>
                </div>

                <div className='vkproxyField'>
                    <div className='vkproxyLabel'>Группа</div>
                    <select className='vkproxyControl' value={groupAlias} onChange={(e) => setGroupAlias(e.target.value)}>
                        {groups.map((g) => (
                            <option key={g.alias} value={g.alias}>
                                {g.alias} ({g.group_id})
                            </option>
                        ))}
                    </select>
                </div>

                <div className='vkproxyTabs'>
                    <button className={`vkproxyTab${tab === 'scheduled' ? ' vkproxyTab--active' : ''}`} onClick={() => setTab('scheduled')}>
                        Отложенные
                    </button>
                    <button className={`vkproxyTab${tab === 'posts' ? ' vkproxyTab--active' : ''}`} onClick={() => setTab('posts')}>
                        Посты
                    </button>
                    <button className={`vkproxyTab${tab === 'wiki' ? ' vkproxyTab--active' : ''}`} onClick={() => setTab('wiki')}>
                        Статьи (wiki)
                    </button>
                </div>

                {tab === 'posts' && (
                    <>
                        <div className='vkproxyHeader vkproxyHeader--sub'>
                            <strong>Последние посты</strong>
                            <button className='vkproxyButton vkproxyButton--ghost' onClick={() => loadPosts(groupAlias)} disabled={busy}>↻</button>
                        </div>
                        <div className='vkproxyPostsList'>
                            {posts.map((p) => (
                                <div key={p.id} className={`vkproxyPostItem${selectedPostId === p.id ? ' vkproxyPostItem--active' : ''}`}>
                                    <div className='vkproxyMeta'>#{p.id} {formatUnix(p.date)}</div>
                                    <div className='vkproxyPostText'>{clip(p.text || '', 180) || <i>(empty)</i>}</div>
                                    <div className='vkproxyRow'>
                                        <button className='vkproxyButton vkproxyButton--ghost' onClick={() => loadPostForEdit(groupAlias, p.id)} disabled={busy || blobBusy}>Редактировать</button>
                                        <button className='vkproxyButton vkproxyButton--ghost' onClick={() => deletePost(p.id)} disabled={busy || blobBusy}>Удалить</button>
                                    </div>
                                </div>
                            ))}
                        </div>
                    </>
                )}

                {tab === 'scheduled' && (
                    <>
                        <div className='vkproxyHeader vkproxyHeader--sub'>
                            <strong>Отложенные записи</strong>
                            <button className='vkproxyButton vkproxyButton--ghost' onClick={() => loadScheduled(groupAlias)} disabled={busy}>↻</button>
                        </div>
                        <div className='vkproxyPostsList'>
                            {scheduledPosts.map((p) => (
                                <div key={p.id} className={`vkproxyPostItem${selectedPostId === p.id ? ' vkproxyPostItem--active' : ''}`}>
                                    <div className='vkproxyMeta'>#{p.id} → {formatUnix(p.publish_date)}</div>
                                    <div className='vkproxyPostText'>{clip(p.text || '', 180) || <i>(empty)</i>}</div>
                                    <div className='vkproxyRow'>
                                        <button className='vkproxyButton vkproxyButton--ghost' onClick={() => loadPostForEdit(groupAlias, p.id)} disabled={busy || blobBusy}>Редактировать</button>
                                        <button className='vkproxyButton' onClick={() => publishNow(p.id)} disabled={busy || blobBusy}>Опубликовать сейчас</button>
                                        <button className='vkproxyButton vkproxyButton--ghost' onClick={() => deletePost(p.id)} disabled={busy || blobBusy}>Удалить</button>
                                    </div>
                                </div>
                            ))}
                        </div>
                    </>
                )}

                {tab === 'wiki' && (
                    <>
                        <div className='vkproxyHeader vkproxyHeader--sub'>
                            <strong>Wiki-страницы</strong>
                            <div className='vkproxyHeaderActions'>
                                <button className='vkproxyButton vkproxyButton--ghost' onClick={() => loadWikiPages(groupAlias)} disabled={busy}>↻</button>
                                <button className='vkproxyButton vkproxyButton--ghost' onClick={resetWikiEditor} disabled={busy}>+ Новая</button>
                            </div>
                        </div>
                        <div className='vkproxyPostsList'>
                            {wikiPages.map((p) => (
                                <div key={p.page_id} className={`vkproxyPostItem${selectedWikiPageId === p.page_id ? ' vkproxyPostItem--active' : ''}`}>
                                    <div className='vkproxyMeta'>#{p.page_id} {p.views ? `• ${p.views} просмотров` : ''}</div>
                                    <div className='vkproxyPostText'>{p.title || '(без названия)'}</div>
                                    <div className='vkproxyRow'>
                                        <button className='vkproxyButton vkproxyButton--ghost' onClick={() => loadWikiPage(groupAlias, p.page_id)} disabled={busy}>Открыть</button>
                                        {p.view_url && <a className='vkproxyLinkButton' href={p.view_url} target='_blank' rel='noreferrer'>VK</a>}
                                    </div>
                                </div>
                            ))}
                        </div>
                    </>
                )}
            </div>

            <div className='vkproxyRight vkproxyCard'>
                {tab !== 'wiki' && (
                    <>
                        <div className='vkproxyHeader'>
                            <strong>{selectedPostId ? `Редактирование поста #${selectedPostId}` : 'Новый пост'}</strong>
                            <div className='vkproxyHeaderActions'>
                                <button className='vkproxyButton vkproxyButton--ghost' onClick={() => resetPostEditor()} disabled={busy || blobBusy}>Сбросить</button>
                            </div>
                        </div>

                        <div className='vkproxyField'>
                            <div className='vkproxyLabel'>Текст</div>
                            <textarea className='vkproxyControl vkproxyTextarea' rows={10} value={text} onChange={(e) => setText(e.target.value)}/>
                        </div>

                        <div className='vkproxyField'>
                            <div className='vkproxyLabel'>Ссылки (по одной на строку)</div>
                            <textarea className='vkproxyControl vkproxyTextarea' rows={4} value={linksRaw} onChange={(e) => setLinksRaw(e.target.value)}/>
                        </div>

                        <div className='vkproxyField'>
                            <div className='vkproxyLabel'>Отложить публикацию</div>
                            <input className='vkproxyControl' type='datetime-local' value={scheduleAt} onChange={(e) => setScheduleAt(e.target.value)}/>
                        </div>

                        {selectedPost?.attachments?.length ? (
                            <div className='vkproxyPanel'>
                                <div className='vkproxyLabel'>Существующие вложения</div>
                                <div className='vkproxyAttachmentList'>
                                    {selectedPost.attachments.map((a) => (
                                        <label key={a.attachment} className='vkproxyAttachmentItem'>
                                            <input type='checkbox' checked={keepMap[a.attachment] !== false} onChange={() => setKeepMap((prev) => ({...prev, [a.attachment]: !(prev[a.attachment] !== false)}))}/>
                                            <div className='vkproxyAttachmentBody'>
                                                <div className='vkproxyAttachmentTitle'>{a.title || a.kind}</div>
                                                <div className='vkproxyMuted'>{a.attachment}</div>
                                            </div>
                                        </label>
                                    ))}
                                </div>
                            </div>
                        ) : null}

                        <div className='vkproxyPanel'>
                            <div className='vkproxyHeader vkproxyHeader--sub'>
                                <strong>Новые файлы</strong>
                                <label className='vkproxyButton vkproxyButton--ghost'>
                                    {blobBusy ? 'Загрузка…' : 'Добавить'}
                                    <input ref={fileInputRef} className='vkproxyHiddenInput' type='file' multiple onChange={(e) => onFilesPicked(e.target.files)} disabled={busy || blobBusy}/>
                                </label>
                            </div>
                            {uploadedBlobs.length === 0 ? <div className='vkproxyMuted'>Файлы не добавлены</div> : (
                                <div className='vkproxyAttachmentList'>
                                    {uploadedBlobs.map((b) => (
                                        <div key={b.id} className='vkproxyAttachmentItem'>
                                            <div className='vkproxyAttachmentBody'>
                                                <div className='vkproxyAttachmentTitle'>{b.filename}</div>
                                                <div className='vkproxyMuted'>{b.mime_type} {prettySize(b.size)}</div>
                                            </div>
                                            <button className='vkproxyButton vkproxyButton--ghost' onClick={() => removeBlob(b.id)} disabled={busy || blobBusy}>Удалить</button>
                                        </div>
                                    ))}
                                </div>
                            )}
                        </div>

                        <div className='vkproxyActions'>
                            <button className='vkproxyButton' onClick={submitPost} disabled={busy || blobBusy}>
                                {selectedPostId ? 'Сохранить пост' : (scheduleAt ? 'Создать отложенный пост' : 'Опубликовать')}
                            </button>
                        </div>
                    </>
                )}

                {tab === 'wiki' && (
                    <>
                        <div className='vkproxyHeader'>
                            <strong>{selectedWikiPageId ? `Статья #${selectedWikiPageId}` : 'Новая статья (wiki)'}</strong>
                            <div className='vkproxyHeaderActions'>
                                <button className='vkproxyButton vkproxyButton--ghost' onClick={resetWikiEditor} disabled={busy}>Сбросить</button>
                            </div>
                        </div>

                        <div className='vkproxyField'>
                            <div className='vkproxyLabel'>Заголовок</div>
                            <input className='vkproxyControl' value={wikiTitle} onChange={(e) => setWikiTitle(e.target.value)}/>
                        </div>

                        <div className='vkproxyField'>
                            <div className='vkproxyLabel'>Wiki-разметка / текст</div>
                            <textarea className='vkproxyControl vkproxyTextarea' rows={16} value={wikiSource} onChange={(e) => setWikiSource(e.target.value)}/>
                        </div>

                        <div className='vkproxyActions'>
                            <button className='vkproxyButton vkproxyButton--ghost' onClick={previewWiki} disabled={busy}>Превью</button>
                            <button className='vkproxyButton' onClick={saveWiki} disabled={busy}>Сохранить статью</button>
                        </div>

                        <div className='vkproxyPanel'>
                            <div className='vkproxyLabel'>HTML-превью</div>
                            {wikiPreview ? <div className='vkproxyWikiPreview' dangerouslySetInnerHTML={{__html: wikiPreview}}/> : <div className='vkproxyMuted'>Нажмите «Превью», чтобы посмотреть результат pages.parseWiki.</div>}
                        </div>
                    </>
                )}

                {status ? <div className='vkproxyStatus'>{status}</div> : null}
                {error ? <div className='vkproxyError'>{error}</div> : null}
            </div>
        </div>
    );
}
