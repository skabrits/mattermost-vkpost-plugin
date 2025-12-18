import React, {useEffect, useRef, useState} from 'react';
import {apiGet, apiPost, uploadFilesToMattermost} from './api';

type Props = {
    store: any;
};

type Group = {alias: string; group_id: string};
type WallPost = {id: number; text: string};

function getChannelIdFromURL(): string {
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

function getCurrentChannelId(store: any): string {
    return store?.getState?.()?.entities?.channels?.currentChannelId || '';
}

export default function VkProxyPage({store}: Props) {
    const fileInputRef = useRef<HTMLInputElement | null>(null);

    const styles: {[k: string]: React.CSSProperties} = {
        page: {
            padding: 16,
            minHeight: '100vh',
            background: 'var(--center-channel-bg)',
            color: 'var(--center-channel-color)',
        },
        h2: {margin: '0 0 12px 0', color: 'var(--center-channel-color)'},
        h3: {margin: '12px 0 8px 0', color: 'var(--center-channel-color)'},
        hr: {
            border: 'none',
            borderTop: '1px solid rgba(var(--center-channel-color-rgb), 0.16)',
            margin: '14px 0',
        },
        label: {display: 'block', marginBottom: 6, color: 'var(--center-channel-color)'},
        input: {
            width: '100%',
            padding: '8px 10px',
            borderRadius: 6,
            border: '1px solid rgba(var(--center-channel-color-rgb), 0.20)',
            background: 'var(--center-channel-bg)',
            color: 'var(--center-channel-color)',
        },
        select: {
            padding: '8px 10px',
            borderRadius: 6,
            border: '1px solid rgba(var(--center-channel-color-rgb), 0.20)',
            background: 'var(--center-channel-bg)',
            color: 'var(--center-channel-color)',
        },
        textarea: {
            width: '100%',
            padding: '10px',
            borderRadius: 6,
            border: '1px solid rgba(var(--center-channel-color-rgb), 0.20)',
            background: 'var(--center-channel-bg)',
            color: 'var(--center-channel-color)',
            resize: 'vertical',
        },
        btn: {
            padding: '8px 12px',
            borderRadius: 6,
            border: '1px solid rgba(var(--center-channel-color-rgb), 0.18)',
            background: 'transparent',
            color: 'var(--center-channel-color)',
            cursor: 'pointer',
        },
        btnPrimary: {
            padding: '8px 12px',
            borderRadius: 6,
            border: '1px solid rgba(var(--button-bg-rgb), 1)',
            background: 'var(--button-bg)',
            color: 'var(--button-color)',
            cursor: 'pointer',
        },
        muted: {fontSize: 12, color: 'rgba(var(--center-channel-color-rgb), 0.72)'},
        status: {
            marginTop: 12,
            padding: 10,
            borderRadius: 6,
            border: '1px solid rgba(var(--center-channel-color-rgb), 0.18)',
            background: 'rgba(var(--center-channel-color-rgb), 0.06)',
            color: 'var(--center-channel-color)',
        },
        row: {display: 'flex', gap: 8, alignItems: 'center'},
    };

    const [channelId, setChannelId] = useState<string>(() => {
        const fromStore = getCurrentChannelId(store);
        return fromStore || getChannelIdFromURL();
    });

    const [groups, setGroups] = useState<Group[]>([]);
    const [groupAlias, setGroupAlias] = useState('');

    const [token, setToken] = useState('');
    const [tokenStatus, setTokenStatus] = useState<string>('');

    const [text, setText] = useState('');
    const [files, setFiles] = useState<FileList | null>(null);

    const [busy, setBusy] = useState(false);
    const [status, setStatus] = useState<string>('');

    const [posts, setPosts] = useState<WallPost[]>([]);
    const [listCount, setListCount] = useState(10);

    const [editPostId, setEditPostId] = useState<number>(0);
    const [editText, setEditText] = useState('');

    useEffect(() => {
        // подписка на смену currentChannelId
        if (!store?.subscribe) {
            return;
        }
        const unsub = store.subscribe(() => {
            const cid = getCurrentChannelId(store);
            if (cid) {              // <-- ключ
                setChannelId(cid);
            }
        });
        return () => {
            if (typeof unsub === 'function') {
                unsub();
            }
        };
    }, [store]);

    useEffect(() => {
        (async () => {
            try {
                const g = await apiGet('/api/v1/groups');
                setGroups(g);
                if (g.length > 0) {
                    setGroupAlias(g[0].alias);
                }
            } catch (e: any) {
                setStatus(`Ошибка загрузки групп: ${e.message}`);
            }
        })();
    }, []);

    async function saveToken() {
        setTokenStatus('');
        try {
            await apiPost('/api/v1/me/vk_token', {access_token: token});
            setTokenStatus('OK: токен сохранён');
        } catch (e: any) {
            setTokenStatus(`Ошибка: ${e.message}`);
        }
    }

    async function createPost() {
        setBusy(true);
        setStatus('');
        try {
            let fileIds: string[] = [];
            const cid = channelId || getChannelIdFromURL();
            if (files && files.length > 0) {
                if (!cid) {
                    throw new Error('currentChannelId пустой: открой страницу из канала Mattermost');
                }
                fileIds = await uploadFilesToMattermost(cid, files);
            }

            const resp = await apiPost('/api/v1/wall/post', {
                group_alias: groupAlias,
                text,
                file_ids: fileIds,
            });

            setStatus(`Пост создан: ${resp.link || 'OK'}`);
            setText('');
            setFiles(null);
        } catch (e: any) {
            setStatus(`Ошибка: ${e.message}`);
        } finally {
            setBusy(false);
        }
    }

    async function loadPosts() {
        setBusy(true);
        setStatus('');
        try {
            const resp = await apiGet(`/api/v1/wall/list?group_alias=${encodeURIComponent(groupAlias)}&count=${listCount}`);
            setPosts(resp || []);
        } catch (e: any) {
            setStatus(`Ошибка: ${e.message}`);
        } finally {
            setBusy(false);
        }
    }

    async function editPost() {
        setBusy(true);
        setStatus('');
        try {
            const resp = await apiPost('/api/v1/wall/edit', {
                group_alias: groupAlias,
                post_id: editPostId,
                text: editText,
                file_ids: [],
            });
            setStatus(`Пост обновлён: ${resp.link || 'OK'}`);
        } catch (e: any) {
            setStatus(`Ошибка: ${e.message}`);
        } finally {
            setBusy(false);
        }
    }

    return (
        <div style={styles.page}>
            <h2 style={styles.h2}>VK Proxy</h2>

            <div style={styles.muted}>
                currentChannelId: {channelId || '(empty)'}
            </div>

            <div style={{marginTop: 12}}>
                <div style={styles.label}><b>Группа:</b></div>
                <select style={styles.select} value={groupAlias} onChange={(e) => setGroupAlias(e.target.value)}>
                    {groups.map((g) => (
                        <option key={g.alias} value={g.alias}>{g.alias} (id={g.group_id})</option>
                    ))}
                </select>
            </div>

            <hr style={styles.hr}/>

            <div style={{marginBottom: 12}}>
                <h3 style={styles.h3}>VK user token</h3>
                <div style={{display: 'flex', gap: 8}}>
                    <input
                        style={{flex: 1}}
                        type="password"
                        placeholder="VK access_token (user)"
                        value={token}
                        onChange={(e) => setToken(e.target.value)}
                    />
                    <button onClick={saveToken} style={styles.btnPrimary} disabled={!token}>Сохранить</button>
                </div>
                {tokenStatus && <div style={{marginTop: 6}}>{tokenStatus}</div>}
            </div>

            <hr/>

            <div style={{marginBottom: 12}}>
                <h3 style={styles.h3}>Новый пост</h3>
                <textarea
                    style={{width: '100%', height: 140}}
                    placeholder="Текст поста"
                    value={text}
                    onChange={(e) => setText(e.target.value)}
                />
                <div style={{marginTop: 8}}>
                    {/* скрытый input */}
                    <input
                        ref={fileInputRef}
                        type="file"
                        accept="image/*"
                        multiple
                        style={{display: 'none'}}
                        onChange={(e) => setFiles(e.target.files)}
                    />

                    <div style={styles.row}>
                        <button
                        type="button"
                        style={styles.btn}
                        onClick={() => fileInputRef.current?.click()}
                        >
                        Выбрать изображения…
                        </button>

                        <button
                        type="button"
                        style={styles.btn}
                        onClick={() => {
                            setFiles(null);
                            if (fileInputRef.current) fileInputRef.current.value = '';
                        }}
                        disabled={!files || files.length === 0}
                        >
                        Очистить
                        </button>

                        <div style={styles.muted}>
                        {files && files.length > 0 ? `${files.length} файл(а)` : 'Файлы не выбраны'}
                        </div>
                    </div>

                    {files && files.length > 0 && (
                        <div style={{marginTop: 6, ...styles.muted}}>
                        {Array.from(files).slice(0, 3).map((f) => f.name).join(', ')}
                        {files.length > 3 ? ` … +${files.length - 3}` : ''}
                        </div>
                    )}
                </div>

                <div style={{marginTop: 8}}>
                    <button onClick={createPost} style={styles.btnPrimary} disabled={busy || !groupAlias || !text.trim()}>
                        {busy ? 'Отправляю…' : 'Опубликовать'}
                    </button>
                </div>
            </div>

            <hr/>

            <div style={{marginBottom: 12}}>
                <h3 style={styles.h3}>Список постов</h3>
                <div style={{display: 'flex', gap: 8, alignItems: 'center'}}>
                    <input
                        type="number"
                        value={listCount}
                        min={1}
                        max={100}
                        onChange={(e) => setListCount(Number(e.target.value))}
                    />
                    <button onClick={loadPosts} disabled={busy || !groupAlias}>Обновить</button>
                </div>
                <div style={{marginTop: 8}}>
                    {posts.map((p) => (
                        <div key={p.id} style={{padding: 8, border: '1px solid #ddd', borderRadius: 6, marginBottom: 8}}>
                            <div><b>id={p.id}</b></div>
                            <div style={{whiteSpace: 'pre-wrap'}}>{p.text}</div>
                        </div>
                    ))}
                </div>
            </div>

            <hr/>

            <div style={{marginBottom: 12}}>
                <h3 style={styles.h3}>Редактировать пост</h3>
                <div style={{display: 'flex', gap: 8, marginBottom: 8}}>
                    <input
                        type="number"
                        placeholder="post_id"
                        value={editPostId || ''}
                        onChange={(e) => setEditPostId(Number(e.target.value))}
                    />
                </div>
                <textarea
                    style={{width: '100%', height: 120}}
                    placeholder="Новый текст"
                    value={editText}
                    onChange={(e) => setEditText(e.target.value)}
                />
                <div style={{marginTop: 8}}>
                    <button onClick={editPost} disabled={busy || !groupAlias || editPostId <= 0 || !editText.trim()}>
                        {busy ? 'Сохраняю…' : 'Сохранить'}
                    </button>
                </div>
            </div>

            {status && <div style={styles.status}>{status}</div>}
        </div>
    );
}
