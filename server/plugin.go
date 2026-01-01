package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

// ===== plugin configuration from Mattermost settings =====

type configuration struct {
	ConfigFilePath string
}

// ===== internal config.json structures =====

type Plugin struct {
	plugin.MattermostPlugin

	confPath string
	mu       sync.RWMutex
	cfg      *Config
	httpc    *http.Client
}

type Config struct {
	LogPath          string              `json:"log_path"`
	AdminUserToken   string              `json:"admin_user_token"`   // refresh_token (optional if AdminAccessToken set)
	AdminAccessToken string              `json:"admin_access_token"` // ready access_token (optional if AdminUserToken set)
	VKGroups         map[string]*VKGroup `json:"vk_groups"`
	Users            map[string]*User    `json:"users"`
}

type VKGroup struct {
	GroupID    string `json:"group_id"`
	GroupToken string `json:"group_token,omitempty"` // group token, optional
}

type User struct {
	Username string `json:"username"`
	UserID   string `json:"user_id"`
	Admin    bool   `json:"admin"`

	VkUserAccessToken string `json:"vk_user_access_token,omitempty"` // NEW
}

// ===== VK API constants / types =====

const (
	vkAPIBaseURL    = "https://api.vk.com/method"
	vkAPIVersion    = "5.131"
	vkOAuthTokenURL = "https://id.vk.com/oauth2/auth"
)

type VkApiError struct {
	Code int
	Msg  string
}

func (e *VkApiError) Error() string {
	if e.Code != 0 {
		return fmt.Sprintf("VK API error %d: %s", e.Code, e.Msg)
	}
	return e.Msg
}

type vkError struct {
	ErrorCode int    `json:"error_code"`
	ErrorMsg  string `json:"error_msg"`
}

type vkEnvelope struct {
	Response json.RawMessage `json:"response"`
	Error    *vkError        `json:"error"`
}

type oauthResponse struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	ExpiresIn        int    `json:"expires_in"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

type wallUploadServerResponse struct {
	UploadURL string `json:"upload_url"`
}

type uploadResult struct {
	Photo  string `json:"photo"`
	Server int    `json:"server"`
	Hash   string `json:"hash"`
}

type docUploadResult struct {
	File string `json:"file"`
}

type savedDoc struct {
	ID        int    `json:"id"`
	OwnerID   int    `json:"owner_id"`
	AccessKey string `json:"access_key,omitempty"`
	Title     string `json:"title,omitempty"`
	Ext       string `json:"ext,omitempty"`
	URL       string `json:"url,omitempty"`
	Size      int    `json:"size,omitempty"`
}

type docSaveResponse struct {
	Type string   `json:"type"`
	Doc  savedDoc `json:"doc"`
}

type videoSaveResult struct {
	UploadURL string `json:"upload_url"`
	VideoID   int    `json:"video_id"`
	OwnerID   int    `json:"owner_id"`
	AccessKey string `json:"access_key,omitempty"`
}

// Full post + attachments for UI edit preview
type apiWallAttachment struct {
	Kind       string `json:"kind"`
	Attachment string `json:"attachment"`
	Title      string `json:"title,omitempty"`
	ThumbURL   string `json:"thumb_url,omitempty"`
	URL        string `json:"url,omitempty"`
	Size       int    `json:"size,omitempty"`
}

type apiWallPostFull struct {
	ID          int                 `json:"id"`
	Text        string              `json:"text"`
	Attachments []apiWallAttachment `json:"attachments"`
}

// VK wall.getById structures (only fields we need)
type vkWallPostFull struct {
	ID          int                `json:"id"`
	Text        string             `json:"text"`
	Attachments []vkWallAttachment `json:"attachments"`
}

type vkWallAttachment struct {
	Type  string   `json:"type"`
	Photo *vkPhoto `json:"photo,omitempty"`
	Doc   *vkDoc   `json:"doc,omitempty"`
	Video *vkVideo `json:"video,omitempty"`
	Link  *vkLink  `json:"link,omitempty"`
}

type vkPhoto struct {
	ID        int           `json:"id"`
	OwnerID   int           `json:"owner_id"`
	AccessKey string        `json:"access_key,omitempty"`
	Sizes     []vkPhotoSize `json:"sizes,omitempty"`
}

type vkPhotoSize struct {
	URL    string `json:"url"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
	Type   string `json:"type,omitempty"`
}

type vkDoc struct {
	ID        int    `json:"id"`
	OwnerID   int    `json:"owner_id"`
	AccessKey string `json:"access_key,omitempty"`
	Title     string `json:"title,omitempty"`
	Ext       string `json:"ext,omitempty"`
	Size      int    `json:"size,omitempty"`
	URL       string `json:"url,omitempty"`
}

type vkVideo struct {
	ID        int       `json:"id"`
	OwnerID   int       `json:"owner_id"`
	AccessKey string    `json:"access_key,omitempty"`
	Title     string    `json:"title,omitempty"`
	Image     []vkImage `json:"image,omitempty"`
}

type vkImage struct {
	URL    string `json:"url"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

type vkLink struct {
	URL     string `json:"url"`
	Title   string `json:"title,omitempty"`
	Caption string `json:"caption,omitempty"`
}

type savedPhoto struct {
	ID        int    `json:"id"`
	OwnerID   int    `json:"owner_id"`
	AccessKey string `json:"access_key,omitempty"`
}

type wallPost struct {
	ID   int    `json:"id"`
	Text string `json:"text"`
}

type wallGetResponse struct {
	Count int        `json:"count"`
	Items []wallPost `json:"items"`
}

// ===== Mattermost plugin lifecycle =====

func (p *Plugin) OnConfigurationChange() error {
	var c configuration
	if err := p.API.LoadPluginConfiguration(&c); err != nil {
		return err
	}
	p.confPath = strings.TrimSpace(c.ConfigFilePath)
	return nil
}

func (p *Plugin) OnActivate() error {
	if err := p.OnConfigurationChange(); err != nil {
		return err
	}
	if p.confPath == "" {
		return errors.New("ConfigFilePath is empty in plugin settings")
	}
	if err := p.ensureConfig(); err != nil {
		return err
	}

	p.httpc = &http.Client{Timeout: 60 * time.Second}

	commands := []struct {
		trigger string
		help    string
	}{
		{"vk_post", "/vk_post <group_alias> <message> [attachments...] — отправить пост в группу VK"},
		{"vk_list_posts", "/vk_list_posts <group_alias> [count] — показать последние посты в группе VK"},
		{"vk_edit_post", "/vk_edit_post <group_alias> <post_id> <message> [attachments...] — отредактировать пост в группе VK"},

		{"vk_add_user", "/vk_add_user <username> — добавить пользователя (админ)"},
		{"vk_remove_user", "/vk_remove_user <username|id> — удалить пользователя (админ)"},
		{"vk_list_users", "/vk_list_users — список пользователей (админ)"},

		{"vk_add_group", "/vk_add_group <alias> <group_id> [group_token] — добавить группу VK (админ)"},
		{"vk_remove_group", "/vk_remove_group <alias> — удалить группу VK (админ)"},
		{"vk_list_groups", "/vk_list_groups — список групп VK (админ)"},

		{"vk_show_log", "/vk_show_log [n] — показать последние n строк лога (админ)"},
	}
	for _, c := range commands {
		if err := p.registerCommand(c.trigger, c.help); err != nil {
			return err
		}
	}

	p.API.LogInfo("vkpost plugin activated")
	return nil
}

// ===== config file load / write =====

func (p *Plugin) ensureConfig() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(p.confPath), 0o755); err != nil {
		return fmt.Errorf("mkdir config dir: %w", err)
	}

	if _, err := os.Stat(p.confPath); os.IsNotExist(err) {
		def := &Config{
			LogPath:          filepath.Join(filepath.Dir(p.confPath), "vkpost.log"),
			AdminUserToken:   "",
			AdminAccessToken: "",
			VKGroups:         map[string]*VKGroup{},
			Users:            map[string]*User{},
		}
		if err := writeJSON(p.confPath, def); err != nil {
			return err
		}
		p.cfg = def
		return nil
	}

	var cfg Config
	if err := readJSON(p.confPath, &cfg); err != nil {
		return err
	}
	if cfg.VKGroups == nil {
		cfg.VKGroups = map[string]*VKGroup{}
	}
	if cfg.Users == nil {
		cfg.Users = map[string]*User{}
	}
	p.cfg = &cfg
	return nil
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// ===== logging =====

func (p *Plugin) logf(format string, args ...any) {
	msg := fmt.Sprintf(time.Now().Format(time.RFC3339)+" "+format+"\n", args...)
	p.API.LogInfo(msg)

	p.mu.RLock()
	logPath := ""
	if p.cfg != nil {
		logPath = p.cfg.LogPath
	}
	p.mu.RUnlock()

	if logPath == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(logPath), 0o755)
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err == nil {
		defer f.Close()
		_, _ = f.WriteString(msg)
	}
}

func (p *Plugin) riskyLogf(format string, args ...any) {
	// То же самое, но без RLock вокруг cfg (используем там, где уже держим Lock)
	msg := fmt.Sprintf(time.Now().Format(time.RFC3339)+" "+format+"\n", args...)
	p.API.LogInfo(msg)

	logPath := ""
	if p.cfg != nil {
		logPath = p.cfg.LogPath
	}
	if logPath == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(logPath), 0o755)
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err == nil {
		defer f.Close()
		_, _ = f.WriteString(msg)
	}
}

// ===== command registration =====

func (p *Plugin) registerCommand(trigger, help string) error {
	cmd := &model.Command{
		Trigger:          trigger,
		AutoComplete:     true,
		AutoCompleteDesc: help,
		AutoCompleteHint: "",
	}
	return p.API.RegisterCommand(cmd)
}

// ===== command dispatch =====

func (p *Plugin) ExecuteCommand(c *plugin.Context, args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	trigger := strings.TrimPrefix(strings.SplitN(args.Command, " ", 2)[0], "/")
	text := strings.TrimSpace(strings.TrimPrefix(args.Command, "/"+trigger))
	p.logf("REQ trigger=%s user=%s text=%q", trigger, args.UserId, text)

	switch trigger {
	case "vk_post":
		return p.handleVkPost(args, text)
	case "vk_list_posts":
		return p.handleVkListPosts(args, text)
	case "vk_edit_post":
		return p.handleVkEditPost(args, text)

	case "vk_add_user":
		return p.handleAddUser(args, text)
	case "vk_remove_user":
		return p.handleRemoveUser(args, text)
	case "vk_list_users":
		return p.handleListUsers(args)

	case "vk_add_group":
		return p.handleAddGroup(args, text)
	case "vk_remove_group":
		return p.handleRemoveGroup(args, text)
	case "vk_list_groups":
		return p.handleListGroups(args)

	case "vk_show_log":
		return p.handleShowLog(args, text)

	default:
		return &model.CommandResponse{
			ResponseType: model.CommandResponseTypeEphemeral,
			Text:         "Unknown command",
			ChannelId:    args.ChannelId,
		}, nil
	}
}

// ===== user / group helpers =====

func (p *Plugin) isAdmin(userID string) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.cfg == nil {
		return false
	}
	if u := p.cfg.Users[userID]; u != nil {
		return u.Admin
	}
	return false
}

// ensures that user is present in cfg.Users – no auto-registration
func (p *Plugin) ensureKnownUser(userID string) (*User, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.cfg == nil {
		return nil, errors.New("конфиг не загружен")
	}
	u := p.cfg.Users[userID]
	if u == nil {
		return nil, fmt.Errorf("Вы не добавлены в список разрешённых пользователей. Обратитесь к администратору.")
	}
	return u, nil
}

func (p *Plugin) withConfig(edit func(*Config) error) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cfg == nil {
		return errors.New("config not loaded")
	}
	if err := edit(p.cfg); err != nil {
		return err
	}
	return writeJSON(p.confPath, p.cfg)
}

// find user by id or username and apply fn
func (p *Plugin) findUserAndDo(cid string, target string, fn func(*User, *Config) error, okPrefix string) (*model.CommandResponse, *model.AppError) {
	var out string
	err := p.withConfig(func(cfg *Config) error {
		// by id
		if u := cfg.Users[target]; u != nil {
			if err := fn(u, cfg); err != nil {
				return err
			}
			out = okPrefix + u.Username
			return nil
		}
		// by username
		for _, u := range cfg.Users {
			if u.Username == target {
				if err := fn(u, cfg); err != nil {
					return err
				}
				out = okPrefix + u.Username
				return nil
			}
		}
		return fmt.Errorf("пользователь не найден")
	})
	if err != nil {
		return resp("Ошибка: "+err.Error(), cid), nil
	}
	return resp(out, cid), nil
}

// ===== admin commands: users =====

func (p *Plugin) handleAddUser(args *model.CommandArgs, text string) (*model.CommandResponse, *model.AppError) {
	if !p.isAdmin(args.UserId) {
		return resp("Доступ только для администратора.", args.ChannelId), nil
	}
	parts := fields(text)
	if len(parts) != 1 {
		return resp("Синтаксис: /vk_add_user <username>", args.ChannelId), nil
	}
	username := strings.TrimSpace(parts[0])
	if username == "" {
		return resp("Синтаксис: /vk_add_user <username>", args.ChannelId), nil
	}
	mmUser, appErr := p.API.GetUserByUsername(username)
	if appErr != nil {
		return resp("Пользователь не найден в Mattermost: "+username, args.ChannelId), nil
	}
	err := p.withConfig(func(cfg *Config) error {
		if cfg.Users == nil {
			cfg.Users = map[string]*User{}
		}
		if _, exists := cfg.Users[mmUser.Id]; exists {
			return fmt.Errorf("пользователь уже добавлен")
		}
		cfg.Users[mmUser.Id] = &User{
			Username: mmUser.Username,
			UserID:   mmUser.Id,
			Admin:    false,
		}
		return nil
	})
	if err != nil {
		return resp("Ошибка: "+err.Error(), args.ChannelId), nil
	}
	return resp("Добавлен пользователь: "+username, args.ChannelId), nil
}

func (p *Plugin) handleRemoveUser(args *model.CommandArgs, text string) (*model.CommandResponse, *model.AppError) {
	if !p.isAdmin(args.UserId) {
		return resp("Доступ только для администратора.", args.ChannelId), nil
	}
	parts := fields(text)
	if len(parts) != 1 {
		return resp("Синтаксис: /vk_remove_user <username|id>", args.ChannelId), nil
	}
	target := parts[0]
	return p.findUserAndDo(args.ChannelId, target, func(u *User, cfg *Config) error {
		delete(cfg.Users, u.UserID)
		return nil
	}, "Удалён пользователь ")
}

func (p *Plugin) handleListUsers(args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	if !p.isAdmin(args.UserId) {
		return resp("Доступ только для администратора.", args.ChannelId), nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.cfg == nil || len(p.cfg.Users) == 0 {
		return resp("Пользователи ещё не настроены.", args.ChannelId), nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Пользователи (%d):\n", len(p.cfg.Users))
	for _, u := range p.cfg.Users {
		fmt.Fprintf(&b, "- %s (id=%s) admin=%v\n", u.Username, u.UserID, u.Admin)
	}
	return resp(b.String(), args.ChannelId), nil
}

// ===== admin commands: vk groups =====

func (p *Plugin) handleAddGroup(args *model.CommandArgs, text string) (*model.CommandResponse, *model.AppError) {
	if !p.isAdmin(args.UserId) {
		return resp("Доступ только для администратора.", args.ChannelId), nil
	}
	parts := fields(text)
	if len(parts) < 2 || len(parts) > 3 {
		return resp("Синтаксис: /vk_add_group <alias> <group_id> [group_token]", args.ChannelId), nil
	}
	alias := parts[0]
	groupID := parts[1]
	if alias == "" || groupID == "" {
		return resp("Синтаксис: /vk_add_group <alias> <group_id> [group_token]", args.ChannelId), nil
	}
	if _, err := strconv.Atoi(groupID); err != nil {
		return resp("group_id должен быть числом.", args.ChannelId), nil
	}
	var groupToken string
	if len(parts) == 3 {
		groupToken = parts[2]
	}
	err := p.withConfig(func(cfg *Config) error {
		if cfg.VKGroups == nil {
			cfg.VKGroups = map[string]*VKGroup{}
		}
		if _, exists := cfg.VKGroups[alias]; exists {
			return fmt.Errorf("группа с alias %q уже существует", alias)
		}
		cfg.VKGroups[alias] = &VKGroup{
			GroupID:    groupID,
			GroupToken: groupToken,
		}
		return nil
	})
	if err != nil {
		return resp("Ошибка: "+err.Error(), args.ChannelId), nil
	}
	return resp(fmt.Sprintf("Добавлена группа %s (id=%s)", alias, groupID), args.ChannelId), nil
}

func (p *Plugin) handleRemoveGroup(args *model.CommandArgs, text string) (*model.CommandResponse, *model.AppError) {
	if !p.isAdmin(args.UserId) {
		return resp("Доступ только для администратора.", args.ChannelId), nil
	}
	parts := fields(text)
	if len(parts) != 1 {
		return resp("Синтаксис: /vk_remove_group <alias>", args.ChannelId), nil
	}
	alias := parts[0]
	err := p.withConfig(func(cfg *Config) error {
		if cfg.VKGroups == nil {
			cfg.VKGroups = map[string]*VKGroup{}
		}
		if _, ok := cfg.VKGroups[alias]; !ok {
			return fmt.Errorf("группа с alias %q не найдена", alias)
		}
		delete(cfg.VKGroups, alias)
		return nil
	})
	if err != nil {
		return resp("Ошибка: "+err.Error(), args.ChannelId), nil
	}
	return resp("Удалена группа: "+alias, args.ChannelId), nil
}

func (p *Plugin) handleListGroups(args *model.CommandArgs) (*model.CommandResponse, *model.AppError) {
	if !p.isAdmin(args.UserId) {
		return resp("Доступ только для администратора.", args.ChannelId), nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.cfg == nil || len(p.cfg.VKGroups) == 0 {
		return resp("Группы VK не настроены.", args.ChannelId), nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Группы VK (%d):\n", len(p.cfg.VKGroups))
	for alias, g := range p.cfg.VKGroups {
		hasToken := g.GroupToken != ""
		fmt.Fprintf(&b, "- %s: id=%s, group_token=%v\n", alias, g.GroupID, hasToken)
	}
	return resp(b.String(), args.ChannelId), nil
}

// ===== admin log command =====

func (p *Plugin) handleShowLog(args *model.CommandArgs, text string) (*model.CommandResponse, *model.AppError) {
	if !p.isAdmin(args.UserId) {
		return resp("Доступ только для администратора.", args.ChannelId), nil
	}
	n := 100
	if t := strings.TrimSpace(text); t != "" {
		if v, err := strconv.Atoi(t); err == nil && v > 0 {
			n = v
		}
	}

	p.mu.RLock()
	logPath := ""
	if p.cfg != nil {
		logPath = p.cfg.LogPath
	}
	p.mu.RUnlock()
	if logPath == "" {
		return resp("Лог не настроен.", args.ChannelId), nil
	}

	lines, err := tailLastLines(logPath, n)
	if err != nil {
		return resp("Ошибка чтения лога: "+err.Error(), args.ChannelId), nil
	}
	return resp("```\n"+strings.Join(lines, "\n")+"\n```", args.ChannelId), nil
}

// ===== VK post / list / edit commands =====

func (p *Plugin) handleVkPost(args *model.CommandArgs, text string) (*model.CommandResponse, *model.AppError) {
	if _, err := p.ensureKnownUser(args.UserId); err != nil {
		return resp(err.Error(), args.ChannelId), nil
	}
	parts := fields(text)
	if len(parts) < 2 {
		return resp("Синтаксис: /vk_post <group_alias> <message> [attachments...]", args.ChannelId), nil
	}
	alias := parts[0]
	message := parts[1]
	if strings.TrimSpace(message) == "" {
		return resp("Текст поста пустой.", args.ChannelId), nil
	}

	var imageSources []string
	var attachments []string
	if len(parts) > 2 {
		for _, t := range parts[2:] {
			p.logf("attach=%s", t)
			if strings.HasPrefix(t, "http://") || strings.HasPrefix(t, "https://") {
				imageSources = append(imageSources, t)
			} else {
				attachments = append(attachments, t)
			}
		}
	}

	postID, groupID, err := p.vkPostOrEdit(alias, 0, message, imageSources, attachments)
	if err != nil {
		var vkErr *VkApiError
		if errors.As(err, &vkErr) {
			return resp("VK API вернул ошибку: "+vkErr.Error(), args.ChannelId), nil
		}
		return resp("Ошибка при отправке поста: "+err.Error(), args.ChannelId), nil
	}
	link := fmt.Sprintf("https://vk.com/wall-%d_%d", groupID, postID)
	p.logf("VK POST user=%s group_alias=%s group_id=%d post_id=%d", args.UserId, alias, groupID, postID)
	return resp("Пост создан: "+link, args.ChannelId), nil
}

func (p *Plugin) handleVkListPosts(args *model.CommandArgs, text string) (*model.CommandResponse, *model.AppError) {
	if _, err := p.ensureKnownUser(args.UserId); err != nil {
		return resp(err.Error(), args.ChannelId), nil
	}
	parts := fields(text)
	if len(parts) < 1 {
		return resp("Синтаксис: /vk_list_posts <group_alias> [count]", args.ChannelId), nil
	}
	alias := parts[0]
	count := 10
	if len(parts) >= 2 {
		if v, err := strconv.Atoi(parts[1]); err == nil && v > 0 && v <= 100 {
			count = v
		}
	}

	// snapshot config
	p.mu.RLock()
	if p.cfg == nil {
		p.mu.RUnlock()
		return resp("config не загружен", args.ChannelId), nil
	}
	group, ok := p.cfg.VKGroups[alias]
	adminAccessToken := p.cfg.AdminAccessToken
	adminUserToken := p.cfg.AdminUserToken
	p.mu.RUnlock()

	if !ok || group == nil {
		return resp("Неизвестная группа alias: "+alias, args.ChannelId), nil
	}
	gid, err := strconv.Atoi(strings.TrimSpace(group.GroupID))
	if err != nil || gid <= 0 {
		return resp(fmt.Sprintf("Некорректный group_id для %s: %q", alias, group.GroupID), args.ChannelId), nil
	}

	// choose token: group token if present, else admin token
	token := group.GroupToken
	if token == "" {
		if adminAccessToken != "" {
			token = adminAccessToken
		} else if adminUserToken != "" {
			token, err = p.ensureAdminAccessToken("читать wall.get")
			if err != nil {
				return resp("Ошибка токена администратора: "+err.Error(), args.ChannelId), nil
			}
		} else {
			return resp("Не настроен ни group_token для группы, ни admin_access_token/admin_user_token", args.ChannelId), nil
		}
	}

	posts, err := p.listGroupPosts(gid, token, count)
	if err != nil {
		var vkErr *VkApiError
		if errors.As(err, &vkErr) {
			return resp("VK API вернул ошибку: "+vkErr.Error(), args.ChannelId), nil
		}
		return resp("Ошибка при получении постов: "+err.Error(), args.ChannelId), nil
	}
	if len(posts) == 0 {
		return resp("В группе пока нет постов.", args.ChannelId), nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Последние %d постов для %s:\n", len(posts), alias)
	for _, wp := range posts {
		text := wp.Text
		runes := []rune(text)
		if len(runes) > 80 {
			text = string(runes[:80]) + "…"
		}
		text = strings.ReplaceAll(text, "\n", " ")
		fmt.Fprintf(&b, "- id=%d: %s\n", wp.ID, text)
	}
	return resp(b.String(), args.ChannelId), nil
}

func (p *Plugin) handleVkEditPost(args *model.CommandArgs, text string) (*model.CommandResponse, *model.AppError) {
	if _, err := p.ensureKnownUser(args.UserId); err != nil {
		return resp(err.Error(), args.ChannelId), nil
	}
	parts := fields(text)
	if len(parts) < 3 {
		return resp("Синтаксис: /vk_edit_post <group_alias> <post_id> <message> [attachments...]", args.ChannelId), nil
	}
	alias := parts[0]
	postID, err := strconv.Atoi(parts[1])
	if err != nil || postID <= 0 {
		return resp("post_id должен быть положительным числом", args.ChannelId), nil
	}
	message := parts[2]
	if strings.TrimSpace(message) == "" {
		return resp("Текст поста пустой.", args.ChannelId), nil
	}

	var imageSources []string
	var attachments []string
	if len(parts) > 3 {
		for _, t := range parts[3:] {
			if strings.HasPrefix(t, "http://") || strings.HasPrefix(t, "https://") {
				imageSources = append(imageSources, t)
			} else {
				attachments = append(attachments, t)
			}
		}
	}

	newPostID, groupID, err := p.vkPostOrEdit(alias, postID, message, imageSources, attachments)
	if err != nil {
		var vkErr *VkApiError
		if errors.As(err, &vkErr) {
			return resp("VK API вернул ошибку: "+vkErr.Error(), args.ChannelId), nil
		}
		return resp("Ошибка при редактировании поста: "+err.Error(), args.ChannelId), nil
	}
	link := fmt.Sprintf("https://vk.com/wall-%d_%d", groupID, newPostID)
	p.logf("VK EDIT user=%s group_alias=%s group_id=%d post_id=%d", args.UserId, alias, groupID, newPostID)
	return resp("Пост отредактирован: "+link, args.ChannelId), nil
}

// ===== VK HTTP helpers =====

func (p *Plugin) vkRequest(method string, params url.Values) (json.RawMessage, error) {
	endpoint := fmt.Sprintf("%s/%s", vkAPIBaseURL, method)

	client := p.httpc
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
		p.httpc = client
	}

	resp, err := client.PostForm(endpoint, params)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("VK API HTTP %d: %s", resp.StatusCode, string(body))
	}

	var env vkEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, err
	}
	if env.Error != nil {
		return nil, &VkApiError{
			Code: env.Error.ErrorCode,
			Msg:  env.Error.ErrorMsg,
		}
	}
	return env.Response, nil
}

func (p *Plugin) loadBinaryFromSource(source string) ([]byte, error) {
	if strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "https://") {
		client := p.httpc
		if client == nil {
			client = &http.Client{Timeout: 30 * time.Second}
			p.httpc = client
		}
		resp, err := client.Get(source)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			body, _ := io.ReadAll(resp.Body)
			return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(body))
		}
		return io.ReadAll(resp.Body)
	}
	// локальный путь (теоретически)
	return os.ReadFile(source)
}

func (p *Plugin) uploadPhotosForWall(groupID int, accessToken string, imageSources []string) ([]string, error) {
	if len(imageSources) == 0 {
		return nil, nil
	}

	params := url.Values{}
	params.Set("group_id", strconv.Itoa(groupID))
	params.Set("access_token", accessToken)
	params.Set("v", vkAPIVersion)

	raw, err := p.vkRequest("photos.getWallUploadServer", params)
	if err != nil {
		return nil, err
	}

	var srv wallUploadServerResponse
	if err := json.Unmarshal(raw, &srv); err != nil {
		return nil, err
	}
	if srv.UploadURL == "" {
		return nil, fmt.Errorf("photos.getWallUploadServer не вернул upload_url")
	}

	client := p.httpc
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
		p.httpc = client
	}

	var attachments []string
	for _, src := range imageSources {
		data, err := p.loadBinaryFromSource(src)
		if err != nil {
			return nil, fmt.Errorf("не удалось загрузить %s: %w", src, err)
		}

		var buf bytes.Buffer
		writer := multipart.NewWriter(&buf)
		part, err := writer.CreateFormFile("photo", "image.jpg")
		if err != nil {
			return nil, err
		}
		if _, err := part.Write(data); err != nil {
			return nil, err
		}
		if err := writer.Close(); err != nil {
			return nil, err
		}

		req, err := http.NewRequest(http.MethodPost, srv.UploadURL, &buf)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", writer.FormDataContentType())

		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("сервер загрузки фото HTTP %d: %s", resp.StatusCode, string(body))
		}

		var up uploadResult
		if err := json.Unmarshal(body, &up); err != nil {
			return nil, fmt.Errorf("неожиданный ответ сервера загрузки фото: %w: %s", err, string(body))
		}
		if up.Photo == "" || up.Server == 0 || up.Hash == "" {
			return nil, fmt.Errorf("неожиданный ответ сервера загрузки фото: %s", string(body))
		}

		saveParams := url.Values{}
		saveParams.Set("group_id", strconv.Itoa(groupID))
		saveParams.Set("photo", up.Photo)
		saveParams.Set("server", strconv.Itoa(up.Server))
		saveParams.Set("hash", up.Hash)
		saveParams.Set("access_token", accessToken)
		saveParams.Set("v", vkAPIVersion)

		rawSave, err := p.vkRequest("photos.saveWallPhoto", saveParams)
		if err != nil {
			return nil, err
		}

		var photos []savedPhoto
		if err := json.Unmarshal(rawSave, &photos); err != nil {
			return nil, fmt.Errorf("photos.saveWallPhoto decode: %w", err)
		}
		if len(photos) == 0 {
			return nil, fmt.Errorf("VK API не вернул данные о сохранённом фото")
		}
		ph := photos[0]
		attachments = append(attachments, fmt.Sprintf("photo%d_%d", ph.OwnerID, ph.ID))
	}

	return attachments, nil
}

func (p *Plugin) getGroupWallPostFull(groupID int, token string, postID int) (*apiWallPostFull, error) {
	ownerID := -groupID
	params := url.Values{}
	params.Set("posts", fmt.Sprintf("%d_%d", ownerID, postID))
	params.Set("access_token", token)
	params.Set("v", vkAPIVersion)

	raw, err := p.vkRequest("wall.getById", params)
	if err != nil {
		return nil, err
	}

	var items []vkWallPostFull
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("wall.getById decode: %w", err)
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("wall.getById: пост не найден")
	}

	vp := items[0]
	out := &apiWallPostFull{
		ID:   vp.ID,
		Text: vp.Text,
		Attachments: make([]apiWallAttachment, 0),
	}
	for _, a := range vp.Attachments {
		if aa, ok := vkAttachmentToAPI(a); ok {
			out.Attachments = append(out.Attachments, aa)
		}
	}
	return out, nil
}

func (p *Plugin) postToGroupWall(groupID int, token string, message string, attachments []string) (int, error) {
	ownerID := -groupID
	params := url.Values{}
	params.Set("owner_id", strconv.Itoa(ownerID))
	params.Set("from_group", "1")
	params.Set("message", message)
	params.Set("access_token", token)
	params.Set("v", vkAPIVersion)
	// Для wall.post нет смысла "форсировать" параметр attachments.
	// Передаём только если есть реальные вложения.
	if len(attachments) > 0 {
		params.Set("attachments", strings.Join(attachments, ","))
	}

	raw, err := p.vkRequest("wall.post", params)
	if err != nil {
		return 0, err
	}

	var resp struct {
		PostID int `json:"post_id"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return 0, fmt.Errorf("wall.post decode: %w", err)
	}
	if resp.PostID == 0 {
		return 0, fmt.Errorf("wall.post вернул пустой post_id")
	}
	return resp.PostID, nil
}

func (p *Plugin) editGroupWallPost(groupID int, token string, postID int, message string, attachments []string, forceAttachments bool) (int, error) {
	ownerID := -groupID
	params := url.Values{}
	params.Set("owner_id", strconv.Itoa(ownerID))
	params.Set("post_id", strconv.Itoa(postID))
	params.Set("message", message)
	params.Set("access_token", token)
	params.Set("v", vkAPIVersion)
	// Для wall.edit: если forceAttachments=true, то пользователь явно управляет вложениями.
	// В частности, если attachments пуст, мы всё равно передаём attachments="" чтобы попытаться очистить вложения.
	if forceAttachments {
		params.Set("attachments", strings.Join(attachments, ","))
	} else if len(attachments) > 0 {
		params.Set("attachments", strings.Join(attachments, ","))
	}

	raw, err := p.vkRequest("wall.edit", params)
	if err != nil {
		return 0, err
	}

	// Иногда возвращает {"post_id": N}
	var resp struct {
		PostID int `json:"post_id"`
	}
	if err := json.Unmarshal(raw, &resp); err == nil && resp.PostID != 0 {
		return resp.PostID, nil
	}

	// Иногда просто 1
	var simple int
	if err := json.Unmarshal(raw, &simple); err == nil && simple == 1 {
		return postID, nil
	}

	return postID, nil
}

func (p *Plugin) listGroupPosts(groupID int, token string, count int) ([]wallPost, error) {
	if count <= 0 {
		count = 10
	}
	if count > 100 {
		count = 100
	}
	params := url.Values{}
	params.Set("owner_id", strconv.Itoa(-groupID))
	params.Set("count", strconv.Itoa(count))
	params.Set("access_token", token)
	params.Set("v", vkAPIVersion)

	raw, err := p.vkRequest("wall.get", params)
	if err != nil {
		return nil, err
	}

	var resp wallGetResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	return resp.Items, nil
}

func (p *Plugin) refreshAccessToken(refreshToken, clientID, clientSecret string) (string, string, int, error) {
	data := url.Values{}
	data.Set("grant_type", "refresh_token")
	data.Set("refresh_token", refreshToken)
	data.Set("client_id", clientID)
	data.Set("client_secret", clientSecret)

	req, err := http.NewRequest(http.MethodPost, vkOAuthTokenURL, strings.NewReader(data.Encode()))
	if err != nil {
		return "", "", 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	client := p.httpc
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
		p.httpc = client
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", "", 0, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", "", 0, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", 0, fmt.Errorf("VK OAuth HTTP %d: %s", resp.StatusCode, string(body))
	}

	var o oauthResponse
	if err := json.Unmarshal(body, &o); err != nil {
		return "", "", 0, err
	}
	if o.Error != "" {
		return "", "", 0, &VkApiError{
			Msg: fmt.Sprintf("VK OAuth error %s: %s", o.Error, o.ErrorDescription),
		}
	}
	if o.AccessToken == "" {
		return "", "", 0, &VkApiError{
			Msg: "VK OAuth не вернул access_token при обновлении по refresh_token.",
		}
	}
	return o.AccessToken, o.RefreshToken, o.ExpiresIn, nil
}

// ensure we have a working admin access_token (from config or refreshed from admin_user_token)
func (p *Plugin) ensureAdminAccessToken(reason string) (string, error) {
	var token string
	err := p.withConfig(func(cfg *Config) error {
		if cfg.AdminAccessToken != "" {
			token = cfg.AdminAccessToken
			return nil
		}
		if cfg.AdminUserToken == "" {
			return fmt.Errorf("нужен admin_access_token или admin_user_token, чтобы %s", reason)
		}
		clientID := os.Getenv("VK_OAUTH_CLIENT_ID")
		clientSecret := os.Getenv("VK_OAUTH_CLIENT_SECRET")
		if clientID == "" || clientSecret == "" {
			return fmt.Errorf("нужны VK_OAUTH_CLIENT_ID и VK_OAUTH_CLIENT_SECRET, чтобы %s", reason)
		}
		acc, newRef, _, err := p.refreshAccessToken(cfg.AdminUserToken, clientID, clientSecret)
		if err != nil {
			return err
		}
		cfg.AdminAccessToken = acc
		token = acc
		if newRef != "" && newRef != cfg.AdminUserToken {
			p.riskyLogf("ВНИМАНИЕ: VK выдал новый admin refresh_token. "+
				"Обновите admin_user_token в config.json на значение ниже:\n%s", newRef)
			cfg.AdminUserToken = newRef
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

// post or edit to group by alias
func (p *Plugin) vkPostOrEdit(alias string, editPostID int, message string, imageSources, attachments []string) (int, int, error) {
	// snapshot config
	p.mu.RLock()
	if p.cfg == nil {
		p.mu.RUnlock()
		return 0, 0, errors.New("config not loaded")
	}
	group, ok := p.cfg.VKGroups[alias]
	adminAccessToken := p.cfg.AdminAccessToken
	adminUserToken := p.cfg.AdminUserToken
	p.mu.RUnlock()

	if !ok || group == nil {
		return 0, 0, fmt.Errorf("неизвестная группа с alias %q", alias)
	}
	gid, err := strconv.Atoi(strings.TrimSpace(group.GroupID))
	if err != nil || gid <= 0 {
		return 0, 0, fmt.Errorf("некорректный group_id для %s: %q", alias, group.GroupID)
	}

	needUserToken := len(imageSources) > 0 || group.GroupToken == ""

	var userToken string
	if needUserToken {
		if adminAccessToken != "" {
			userToken = adminAccessToken
		} else if adminUserToken != "" {
			userToken, err = p.ensureAdminAccessToken("вызвать VK API для постинга")
			if err != nil {
				return 0, 0, err
			}
		} else {
			return 0, 0, fmt.Errorf("не настроен admin_access_token или admin_user_token")
		}
	}

	finalAttachments := append([]string{}, attachments...)
	if len(imageSources) > 0 {
		uploaded, err := p.uploadPhotosForWall(gid, userToken, imageSources)
		if err != nil {
			return 0, 0, err
		}
		finalAttachments = append(finalAttachments, uploaded...)
	}

	wallToken := group.GroupToken
	if needUserToken {
		wallToken = userToken
	}
	if wallToken == "" {
		return 0, 0, errors.New("нет подходящего токена для wall.post / wall.edit")
	}

	var postID int
	if editPostID > 0 {
		// В CLI-командах вложения не форсируем: если пользователь не передал новые вложения,
		// оставляем текущие VK-attachments как есть.
		postID, err = p.editGroupWallPost(gid, wallToken, editPostID, message, finalAttachments, false)
	} else {
		postID, err = p.postToGroupWall(gid, wallToken, message, finalAttachments)
	}
	if err != nil {
		return 0, 0, err
	}
	return postID, gid, nil
}

// ===== misc helpers =====

func fields(s string) []string {
	f := strings.Fields(s)
	out := make([]string, 0, len(f))

	var buf []rune
	inQ := false
	for _, r := range s {
		switch r {
		case '"':
			if inQ {
				out = append(out, strings.TrimSpace(string(buf)))
				buf = buf[:0]
				inQ = false
			} else {
				inQ = true
			}
		case ' ':
			if inQ {
				buf = append(buf, r)
			} else if len(buf) > 0 {
				out = append(out, strings.TrimSpace(string(buf)))
				buf = buf[:0]
			}
		default:
			buf = append(buf, r)
		}
	}
	if len(buf) > 0 {
		out = append(out, strings.TrimSpace(string(buf)))
	}
	if len(out) == 0 {
		return f // fallback
	}
	return out
}

func resp(text string, cid string) *model.CommandResponse {
	return &model.CommandResponse{
		ResponseType: model.CommandResponseTypeInChannel,
		Text:         text,
		ChannelId:    cid,
	}
}

// tailLastLines — вспомогательная функция для лога
func tailLastLines(path string, n int) ([]string, error) {
	if n <= 0 {
		n = 100
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) <= n {
		return lines, nil
	}
	return lines[len(lines)-n:], nil
}

// ===== webapp HTTP API =====

type apiError struct {
	Error string `json:"error"`
}

func writeJSONResp(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func mmUserIDFromReq(r *http.Request) string {
	// Mattermost прокидывает user id в заголовке к plugin endpoints
	// (регистр в Go не важен)
	if v := r.Header.Get("Mattermost-User-Id"); v != "" {
		return v
	}
	if v := r.Header.Get("Mattermost-User-ID"); v != "" {
		return v
	}
	if v := r.Header.Get("X-Mattermost-User-Id"); v != "" {
		return v
	}
	return ""
}

func (p *Plugin) userIDFromHTTP(c *plugin.Context, r *http.Request) string {
	// 1) Самый правильный путь для ServeHTTP: Mattermost прокидывает это в заголовке
	uid := r.Header.Get("Mattermost-User-Id")
	if uid == "" {
		uid = r.Header.Get("X-Mattermost-User-Id")
	}
	if uid != "" {
		return uid
	}

	// 2) Иногда есть SessionId в контексте
	if c != nil && c.SessionId != "" {
		if s, appErr := p.API.GetSession(c.SessionId); appErr == nil && s != nil && s.UserId != "" {
			return s.UserId
		}
	}

	// 3) Иногда сервер прокидывает SessionId заголовком
	sid := r.Header.Get("Mattermost-Session-Id")
	if sid == "" {
		sid = r.Header.Get("X-Mattermost-Session-Id")
	}
	if sid != "" {
		if s, appErr := p.API.GetSession(sid); appErr == nil && s != nil && s.UserId != "" {
			return s.UserId
		}
	}

	return ""
}

func (p *Plugin) requireKnownUser(r *http.Request) (string, *User, bool) {
	uid := mmUserIDFromReq(r)
	if uid == "" {
		return "", nil, false
	}
	u, err := p.ensureKnownUser(uid)
	if err != nil {
		return uid, nil, false
	}
	return uid, u, true
}

func (p *Plugin) requireKnownUserHTTP(c *plugin.Context, r *http.Request) (string, *User, bool) {
	uid := p.userIDFromHTTP(c, r)
	if uid == "" {
		return "", nil, false
	}
	u, err := p.ensureKnownUser(uid)
	if err != nil {
		return uid, nil, false
	}
	return uid, u, true
}

func (p *Plugin) getVkUserTokenFor(uid string) (string, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.cfg == nil {
		return "", errors.New("config не загружен")
	}
	u := p.cfg.Users[uid]
	if u != nil && strings.TrimSpace(u.VkUserAccessToken) != "" {
		return strings.TrimSpace(u.VkUserAccessToken), nil
	}
	// fallback (legacy): глобальный admin access token, если задан
	if strings.TrimSpace(p.cfg.AdminAccessToken) != "" {
		return strings.TrimSpace(p.cfg.AdminAccessToken), nil
	}
	// или пытаемся обновить по refresh_token, если он задан
	if strings.TrimSpace(p.cfg.AdminUserToken) != "" {
		tok, err := p.ensureAdminAccessToken("вызвать VK API (нужен user token)")
		if err != nil {
			return "", err
		}
		return tok, nil
	}
	return "", errors.New("не задан VK user access_token (ни в профиле пользователя, ни admin_access_token/admin_user_token)")
}

type apiGroup struct {
	Alias   string `json:"alias"`
	GroupID string `json:"group_id"`
}

type apiPostReq struct {
	GroupAlias string   `json:"group_alias"`
	Text       string   `json:"text"`
	FileIDs    []string `json:"file_ids,omitempty"` // Mattermost file_ids
	Links      []string `json:"links,omitempty"`    // опционально: ссылки как attachments (VK это принимает)
}

type apiEditReq struct {
	GroupAlias      string    `json:"group_alias"`
	PostID          int       `json:"post_id"`
	Text            string    `json:"text"`
	KeepAttachments *[]string `json:"keep_attachments,omitempty"` // explicit list of existing VK attachments to keep; if provided empty => clear all
	FileIDs         []string  `json:"file_ids,omitempty"`
	Links           []string  `json:"links,omitempty"`
}

type apiSetTokenReq struct {
	AccessToken string `json:"access_token"`
}

// MM file_id -> VK attachments (photo / video / doc).
// Для любых загрузок нужен VK user access_token.
func formatVKAttachment(kind string, ownerID, id int, accessKey string) string {
	base := fmt.Sprintf("%s%d_%d", kind, ownerID, id)
	if accessKey != "" {
		base += "_" + accessKey
	}
	return base
}

func pickBestPhotoThumbURL(sizes []vkPhotoSize) string {
	best := ""
	bestArea := -1
	for _, s := range sizes {
		if s.URL == "" {
			continue
		}
		area := s.Width * s.Height
		if area > bestArea {
			bestArea = area
			best = s.URL
		}
	}
	if best == "" && len(sizes) > 0 {
		best = sizes[len(sizes)-1].URL
	}
	return best
}

func pickBestVideoThumbURL(img []vkImage) string {
	best := ""
	bestArea := -1
	for _, s := range img {
		if s.URL == "" {
			continue
		}
		area := s.Width * s.Height
		if area > bestArea {
			bestArea = area
			best = s.URL
		}
	}
	if best == "" && len(img) > 0 {
		best = img[len(img)-1].URL
	}
	return best
}

func vkAttachmentToAPI(a vkWallAttachment) (apiWallAttachment, bool) {
	switch a.Type {
	case "photo":
		if a.Photo == nil {
			return apiWallAttachment{}, false
		}
		return apiWallAttachment{
			Kind:       "photo",
			Attachment: formatVKAttachment("photo", a.Photo.OwnerID, a.Photo.ID, a.Photo.AccessKey),
			ThumbURL:   pickBestPhotoThumbURL(a.Photo.Sizes),
		}, true
	case "video":
		if a.Video == nil {
			return apiWallAttachment{}, false
		}
		return apiWallAttachment{
			Kind:       "video",
			Attachment: formatVKAttachment("video", a.Video.OwnerID, a.Video.ID, a.Video.AccessKey),
			Title:      a.Video.Title,
			ThumbURL:   pickBestVideoThumbURL(a.Video.Image),
		}, true
	case "doc":
		if a.Doc == nil {
			return apiWallAttachment{}, false
		}
		title := strings.TrimSpace(a.Doc.Title)
		if a.Doc.Ext != "" && title != "" && !strings.HasSuffix(strings.ToLower(title), "."+strings.ToLower(a.Doc.Ext)) {
			title = title + "." + a.Doc.Ext
		}
		return apiWallAttachment{
			Kind:       "doc",
			Attachment: formatVKAttachment("doc", a.Doc.OwnerID, a.Doc.ID, a.Doc.AccessKey),
			Title:      title,
			URL:        a.Doc.URL,
			Size:       a.Doc.Size,
		}, true
	case "link":
		if a.Link == nil || strings.TrimSpace(a.Link.URL) == "" {
			return apiWallAttachment{}, false
		}
		return apiWallAttachment{
			Kind:       "link",
			Attachment: strings.TrimSpace(a.Link.URL),
			Title:      strings.TrimSpace(a.Link.Title),
		}, true
	default:
		return apiWallAttachment{}, false
	}
}

func (p *Plugin) uploadMMFilesAsWallAttachments(groupID int, userToken string, fileIDs []string) ([]string, error) {
	if len(fileIDs) == 0 {
		return nil, nil
	}

	client := p.httpc
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
		p.httpc = client
	}

	// lazy-loaded upload URLs
	var photoUploadURL string
	var docUploadURL string

	getPhotoUploadURL := func() (string, error) {
		if photoUploadURL != "" {
			return photoUploadURL, nil
		}
		params := url.Values{}
		params.Set("group_id", strconv.Itoa(groupID))
		params.Set("access_token", userToken)
		params.Set("v", vkAPIVersion)

		raw, err := p.vkRequest("photos.getWallUploadServer", params)
		if err != nil {
			return "", err
		}
		var srv wallUploadServerResponse
		if err := json.Unmarshal(raw, &srv); err != nil {
			return "", err
		}
		if srv.UploadURL == "" {
			return "", fmt.Errorf("photos.getWallUploadServer не вернул upload_url")
		}
		photoUploadURL = srv.UploadURL
		return photoUploadURL, nil
	}

	getDocUploadURL := func() (string, error) {
		if docUploadURL != "" {
			return docUploadURL, nil
		}
		params := url.Values{}
		params.Set("group_id", strconv.Itoa(groupID))
		params.Set("access_token", userToken)
		params.Set("v", vkAPIVersion)

		raw, err := p.vkRequest("docs.getWallUploadServer", params)
		if err != nil {
			return "", err
		}
		var srv wallUploadServerResponse
		if err := json.Unmarshal(raw, &srv); err != nil {
			return "", err
		}
		if srv.UploadURL == "" {
			return "", fmt.Errorf("docs.getWallUploadServer не вернул upload_url")
		}
		docUploadURL = srv.UploadURL
		return docUploadURL, nil
	}

	var out []string

	for _, fid := range fileIDs {
		// MM -> bytes
		data, appErr := p.API.GetFile(fid)
		if appErr != nil {
			return nil, fmt.Errorf("MM GetFile(%s): %s", fid, appErr.Error())
		}
		if len(data) == 0 {
			return nil, fmt.Errorf("MM файл пустой: %s", fid)
		}

		// имя файла (если доступно)
		filename := "file"
		if fi, appErr := p.API.GetFileInfo(fid); appErr == nil && fi != nil && fi.Name != "" {
			filename = fi.Name
		}

		// mime-type
		ctype := ""
		if fi, appErr := p.API.GetFileInfo(fid); appErr == nil && fi != nil && fi.MimeType != "" {
			ctype = fi.MimeType
		}
		if ctype == "" {
			ctype = http.DetectContentType(data[:min(512, len(data))])
		}

		switch {
		case strings.HasPrefix(ctype, "image/"):
			uploadURL, err := getPhotoUploadURL()
			if err != nil {
				return nil, err
			}

			var buf bytes.Buffer
			writer := multipart.NewWriter(&buf)
			part, err := writer.CreateFormFile("photo", filename)
			if err != nil {
				return nil, err
			}
			if _, err := part.Write(data); err != nil {
				return nil, err
			}
			if err := writer.Close(); err != nil {
				return nil, err
			}

			req, err := http.NewRequest(http.MethodPost, uploadURL, &buf)
			if err != nil {
				return nil, err
			}
			req.Header.Set("Content-Type", writer.FormDataContentType())

			resp, err := client.Do(req)
			if err != nil {
				return nil, err
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				return nil, fmt.Errorf("VK photo upload HTTP %d: %s", resp.StatusCode, string(body))
			}

			var up uploadResult
			if err := json.Unmarshal(body, &up); err != nil {
				return nil, fmt.Errorf("VK photo upload decode: %w (%s)", err, string(body))
			}
			if up.Photo == "" || up.Server == 0 || up.Hash == "" {
				return nil, fmt.Errorf("VK photo upload unexpected: %s", string(body))
			}

			saveParams := url.Values{}
			saveParams.Set("group_id", strconv.Itoa(groupID))
			saveParams.Set("photo", up.Photo)
			saveParams.Set("server", strconv.Itoa(up.Server))
			saveParams.Set("hash", up.Hash)
			saveParams.Set("access_token", userToken)
			saveParams.Set("v", vkAPIVersion)

			rawSave, err := p.vkRequest("photos.saveWallPhoto", saveParams)
			if err != nil {
				return nil, err
			}
			var photos []savedPhoto
			if err := json.Unmarshal(rawSave, &photos); err != nil {
				return nil, fmt.Errorf("photos.saveWallPhoto decode: %w", err)
			}
			if len(photos) == 0 {
				return nil, fmt.Errorf("photos.saveWallPhoto: пустой ответ")
			}
			ph := photos[0]
			out = append(out, formatVKAttachment("photo", ph.OwnerID, ph.ID, ph.AccessKey))

		case strings.HasPrefix(ctype, "video/"):
			// 1) video.save -> upload_url + ids
			saveParams := url.Values{}
			saveParams.Set("group_id", strconv.Itoa(groupID))
			saveParams.Set("name", filename)
			saveParams.Set("access_token", userToken)
			saveParams.Set("v", vkAPIVersion)

			rawSave, err := p.vkRequest("video.save", saveParams)
			if err != nil {
				return nil, err
			}
			var vs videoSaveResult
			if err := json.Unmarshal(rawSave, &vs); err != nil {
				return nil, fmt.Errorf("video.save decode: %w", err)
			}
			if vs.UploadURL == "" || vs.VideoID == 0 || vs.OwnerID == 0 {
				return nil, fmt.Errorf("video.save unexpected: %s", string(rawSave))
			}

			// 2) upload the file
			var buf bytes.Buffer
			writer := multipart.NewWriter(&buf)
			part, err := writer.CreateFormFile("video_file", filename)
			if err != nil {
				return nil, err
			}
			if _, err := part.Write(data); err != nil {
				return nil, err
			}
			if err := writer.Close(); err != nil {
				return nil, err
			}

			req, err := http.NewRequest(http.MethodPost, vs.UploadURL, &buf)
			if err != nil {
				return nil, err
			}
			req.Header.Set("Content-Type", writer.FormDataContentType())

			resp, err := client.Do(req)
			if err != nil {
				return nil, err
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				return nil, fmt.Errorf("VK video upload HTTP %d: %s", resp.StatusCode, string(body))
			}

			// VK обычно возвращает JSON со статусом; нам достаточно успеха HTTP 2xx
			out = append(out, formatVKAttachment("video", vs.OwnerID, vs.VideoID, vs.AccessKey))

		default:
			// 1) docs.getWallUploadServer
			uploadURL, err := getDocUploadURL()
			if err != nil {
				return nil, err
			}

			// 2) upload file -> {"file":"..."}
			var buf bytes.Buffer
			writer := multipart.NewWriter(&buf)
			part, err := writer.CreateFormFile("file", filename)
			if err != nil {
				return nil, err
			}
			if _, err := part.Write(data); err != nil {
				return nil, err
			}
			if err := writer.Close(); err != nil {
				return nil, err
			}

			req, err := http.NewRequest(http.MethodPost, uploadURL, &buf)
			if err != nil {
				return nil, err
			}
			req.Header.Set("Content-Type", writer.FormDataContentType())

			resp, err := client.Do(req)
			if err != nil {
				return nil, err
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				return nil, fmt.Errorf("VK doc upload HTTP %d: %s", resp.StatusCode, string(body))
			}

			var up docUploadResult
			if err := json.Unmarshal(body, &up); err != nil {
				return nil, fmt.Errorf("VK doc upload decode: %w (%s)", err, string(body))
			}
			if up.File == "" {
				return nil, fmt.Errorf("VK doc upload unexpected: %s", string(body))
			}

			// 3) docs.save
			saveParams := url.Values{}
			saveParams.Set("file", up.File)
			saveParams.Set("title", filename)
			saveParams.Set("access_token", userToken)
			saveParams.Set("v", vkAPIVersion)

			rawSave, err := p.vkRequest("docs.save", saveParams)
			if err != nil {
				return nil, err
			}

			var ds docSaveResponse
			if err := json.Unmarshal(rawSave, &ds); err == nil && ds.Doc.ID != 0 && ds.Doc.OwnerID != 0 {
				out = append(out, formatVKAttachment("doc", ds.Doc.OwnerID, ds.Doc.ID, ds.Doc.AccessKey))
				continue
			}

			// fallback: иногда VK возвращает массив
			var dsa []docSaveResponse
			if err := json.Unmarshal(rawSave, &dsa); err == nil && len(dsa) > 0 && dsa[0].Doc.ID != 0 {
				d := dsa[0].Doc
				out = append(out, formatVKAttachment("doc", d.OwnerID, d.ID, d.AccessKey))
				continue
			}

			return nil, fmt.Errorf("docs.save unexpected: %s", string(rawSave))
		}
	}

	return out, nil
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func (p *Plugin) ServeHTTP(c *plugin.Context, w http.ResponseWriter, r *http.Request) {
	// ожидаем /api/v1/...
	if !strings.HasPrefix(r.URL.Path, "/api/") {
		http.NotFound(w, r)
		return
	}

	uid, _, ok := p.requireKnownUserHTTP(c, r)
	if !ok {
		writeJSONResp(w, http.StatusUnauthorized, apiError{Error: "unauthorized: user not allowed"})
		return
	}

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/groups":
		p.mu.RLock()
		cfg := p.cfg
		p.mu.RUnlock()
		if cfg == nil {
			writeJSONResp(w, 500, apiError{Error: "config not loaded"})
			return
		}
		groups := make([]apiGroup, 0, len(cfg.VKGroups))
		for alias, g := range cfg.VKGroups {
			groups = append(groups, apiGroup{Alias: alias, GroupID: g.GroupID})
		}
		writeJSONResp(w, 200, groups)
		return

	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/me/vk_token":
		var req apiSetTokenReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSONResp(w, 400, apiError{Error: "bad json"})
			return
		}
		tok := strings.TrimSpace(req.AccessToken)
		if tok == "" {
			writeJSONResp(w, 400, apiError{Error: "access_token is empty"})
			return
		}
		err := p.withConfig(func(cfg *Config) error {
			u := cfg.Users[uid]
			if u == nil {
				return fmt.Errorf("user not found in cfg")
			}
			u.VkUserAccessToken = tok
			return nil
		})
		if err != nil {
			writeJSONResp(w, 500, apiError{Error: err.Error()})
			return
		}
		writeJSONResp(w, 200, map[string]any{"ok": true})
		return

	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/wall/get":
		alias := strings.TrimSpace(r.URL.Query().Get("group_alias"))
		pidStr := strings.TrimSpace(r.URL.Query().Get("post_id"))
		if alias == "" || pidStr == "" {
			writeJSONResp(w, 400, apiError{Error: "group_alias and post_id required"})
			return
		}
		pid, err := strconv.Atoi(pidStr)
		if err != nil || pid <= 0 {
			writeJSONResp(w, 400, apiError{Error: "bad post_id"})
			return
		}

		userToken, err := p.getVkUserTokenFor(uid)
		if err != nil {
			writeJSONResp(w, 400, apiError{Error: "VK user token required: " + err.Error()})
			return
		}

		p.mu.RLock()
		group := p.cfg.VKGroups[alias]
		p.mu.RUnlock()
		if group == nil {
			writeJSONResp(w, 400, apiError{Error: "unknown group alias"})
			return
		}
		gid, _ := strconv.Atoi(strings.TrimSpace(group.GroupID))

		post, err := p.getGroupWallPostFull(gid, userToken, pid)
		if err != nil {
			writeJSONResp(w, 500, apiError{Error: err.Error()})
			return
		}
		writeJSONResp(w, 200, post)
		return

	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/wall/list":
		alias := strings.TrimSpace(r.URL.Query().Get("group_alias"))
		countStr := strings.TrimSpace(r.URL.Query().Get("count"))
		count := 10
		if countStr != "" {
			if v, err := strconv.Atoi(countStr); err == nil && v > 0 && v <= 100 {
				count = v
			}
		}
		if alias == "" {
			writeJSONResp(w, 400, apiError{Error: "group_alias required"})
			return
		}

		// ВСЕГДА user token (по твоему требованию)
		userToken, err := p.getVkUserTokenFor(uid)
		if err != nil {
			writeJSONResp(w, 400, apiError{Error: "VK user token required: " + err.Error()})
			return
		}

		p.mu.RLock()
		g := p.cfg.VKGroups[alias]
		p.mu.RUnlock()
		if g == nil {
			writeJSONResp(w, 400, apiError{Error: "unknown group alias"})
			return
		}
		gid, _ := strconv.Atoi(strings.TrimSpace(g.GroupID))

		posts, err := p.listGroupPosts(gid, userToken, count)
		if err != nil {
			writeJSONResp(w, 500, apiError{Error: err.Error()})
			return
		}
		writeJSONResp(w, 200, posts)
		return

	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/wall/post":
		var req apiPostReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSONResp(w, 400, apiError{Error: "bad json"})
			return
		}
		req.GroupAlias = strings.TrimSpace(req.GroupAlias)
		req.Text = strings.TrimRight(req.Text, " \n\t")
		if req.GroupAlias == "" {
			writeJSONResp(w, 400, apiError{Error: "group_alias required"})
			return
		}
		if strings.TrimSpace(req.Text) == "" {
			writeJSONResp(w, 400, apiError{Error: "text is empty"})
			return
		}

		p.mu.RLock()
		group := p.cfg.VKGroups[req.GroupAlias]
		p.mu.RUnlock()
		if group == nil {
			writeJSONResp(w, 400, apiError{Error: "unknown group alias"})
			return
		}
		gid, _ := strconv.Atoi(strings.TrimSpace(group.GroupID))

		// правило:
		// - текст без картинок (FileIDs==0) можно постить "по-старому" (group token или любой доступный)
		// - если есть картинки/файлы -> ОБЯЗАТЕЛЕН user token
		needUserToken := len(req.FileIDs) > 0
		var userToken string
		var err error
		if needUserToken {
			userToken, err = p.getVkUserTokenFor(uid)
			if err != nil {
				writeJSONResp(w, 400, apiError{Error: "VK user token required for attachments: " + err.Error()})
				return
			}
		}

		// attachments = links + uploaded photos
		finalAtt := make([]string, 0, len(req.Links)+len(req.FileIDs))
		for _, l := range req.Links {
			l = strings.TrimSpace(l)
			if l != "" {
				finalAtt = append(finalAtt, l)
			}
		}
		if len(req.FileIDs) > 0 {
			atts, err := p.uploadMMFilesAsWallAttachments(gid, userToken, req.FileIDs)
			if err != nil {
				writeJSONResp(w, 500, apiError{Error: err.Error()})
				return
			}
			finalAtt = append(finalAtt, atts...)
		}

		// token для wall.post:
		// - если нет файлов: можно group token; если его нет — падаем на user/admin
		wallToken := strings.TrimSpace(group.GroupToken)
		if wallToken == "" || needUserToken {
			// при наличии файлов — используем именно user token
			if needUserToken {
				wallToken = userToken
			} else {
				// текст-only, но group token нет => берём user/admin token как запас
				wallToken, err = p.getVkUserTokenFor(uid)
				if err != nil {
					writeJSONResp(w, 400, apiError{Error: "no token available: " + err.Error()})
					return
				}
			}
		}

		postID, err := p.postToGroupWall(gid, wallToken, req.Text, finalAtt)
		if err != nil {
			writeJSONResp(w, 500, apiError{Error: err.Error()})
			return
		}
		writeJSONResp(w, 200, map[string]any{
			"post_id":  postID,
			"group_id": gid,
			"link":     fmt.Sprintf("https://vk.com/wall-%d_%d", gid, postID),
		})
		return

	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/wall/edit":
		var req apiEditReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSONResp(w, 400, apiError{Error: "bad json"})
			return
		}
		req.GroupAlias = strings.TrimSpace(req.GroupAlias)
		req.Text = strings.TrimRight(req.Text, " \n\t")
		if req.GroupAlias == "" || req.PostID <= 0 {
			writeJSONResp(w, 400, apiError{Error: "group_alias and post_id required"})
			return
		}
		if strings.TrimSpace(req.Text) == "" {
			writeJSONResp(w, 400, apiError{Error: "text is empty"})
			return
		}

		// ВСЕГДА user token для edit (по твоему требованию)
		userToken, err := p.getVkUserTokenFor(uid)
		if err != nil {
			writeJSONResp(w, 400, apiError{Error: "VK user token required for edit: " + err.Error()})
			return
		}

		p.mu.RLock()
		group := p.cfg.VKGroups[req.GroupAlias]
		p.mu.RUnlock()
		if group == nil {
			writeJSONResp(w, 400, apiError{Error: "unknown group alias"})
			return
		}
		gid, _ := strconv.Atoi(strings.TrimSpace(group.GroupID))

		finalAtt := make([]string, 0, len(req.Links)+len(req.FileIDs)+8)
		// если передан keep_attachments — считаем, что пользователь явно управляет вложениями (в т.ч. может удалить все)
		if req.KeepAttachments != nil {
			for _, a := range *req.KeepAttachments {
				a = strings.TrimSpace(a)
				if a != "" {
					finalAtt = append(finalAtt, a)
				}
			}
		}
		for _, l := range req.Links {
			l = strings.TrimSpace(l)
			if l != "" {
				finalAtt = append(finalAtt, l)
			}
		}
		if len(req.FileIDs) > 0 {
			atts, err := p.uploadMMFilesAsWallAttachments(gid, userToken, req.FileIDs)
			if err != nil {
				writeJSONResp(w, 500, apiError{Error: err.Error()})
				return
			}
			finalAtt = append(finalAtt, atts...)
		}

		forceAttachments := req.KeepAttachments != nil || len(req.Links) > 0 || len(req.FileIDs) > 0
		newID, err := p.editGroupWallPost(gid, userToken, req.PostID, req.Text, finalAtt, forceAttachments)
		if err != nil {
			writeJSONResp(w, 500, apiError{Error: err.Error()})
			return
		}
		writeJSONResp(w, 200, map[string]any{
			"post_id":  newID,
			"group_id": gid,
			"link":     fmt.Sprintf("https://vk.com/wall-%d_%d", gid, newID),
		})
		return
	}

	writeJSONResp(w, 404, apiError{Error: "not found"})
}

// ===== main entry point =====

func main() {
	plugin.ClientMain(&Plugin{})
}
