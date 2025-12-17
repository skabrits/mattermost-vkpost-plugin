package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

const (
	apiBaseURL      = "https://api.vk.com/method"
	apiVersion      = "5.131"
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

type stringSlice []string

func (s *stringSlice) String() string {
	return strings.Join(*s, ",")
}

func (s *stringSlice) Set(v string) error {
	*s = append(*s, v)
	return nil
}

// vkRequest вызывает метод VK API и возвращает сырой JSON поля "response".
func vkRequest(method string, params url.Values) (json.RawMessage, error) {
	endpoint := fmt.Sprintf("%s/%s", apiBaseURL, method)

	client := &http.Client{Timeout: 15 * time.Second}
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
		return nil &VkApiError{
			Code: env.Error.ErrorCode,
			Msg:  env.Error.ErrorMsg,
		}
	}

	return env.Response, nil
}

// loadBinaryFromSource загружает данные из локального файла или URL.
func loadBinaryFromSource(source string) ([]byte, error) {
	if strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "https://") {
		client := &http.Client{Timeout: 30 * time.Second}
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

	return os.ReadFile(source)
}

type wallUploadServerResponse struct {
	UploadURL string `json:"upload_url"`
}

type uploadResult struct {
	Photo  string `json:"photo"`
	Server int    `json:"server"`
	Hash   string `json:"hash"`
}

type savedPhoto struct {
	ID      int `json:"id"`
	OwnerID int `json:"owner_id"`
}

// uploadPhotosForWall загружает изображения и возвращает список "photo<owner_id>_<id>".
func uploadPhotosForWall(groupID int, accessToken string, imageSources []string) ([]string, error) {
	if len(imageSources) == 0 {
		return nil, nil
	}

	params := url.Values{}
	params.Set("group_id", strconv.Itoa(groupID))
	params.Set("access_token", accessToken)
	params.Set("v", apiVersion)

	raw, err := vkRequest("photos.getWallUploadServer", params)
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

	var attachments []string
	client := &http.Client{Timeout: 60 * time.Second}

	for _, src := range imageSources {
		data, err := loadBinaryFromSource(src)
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

		req, err := http.NewRequest("POST", srv.UploadURL, &buf)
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

		var upRes uploadResult
		if err := json.Unmarshal(body, &upRes); err != nil {
			return nil, fmt.Errorf("неожиданный ответ сервера загрузки фото: %w: %s", err, string(body))
		}

		if upRes.Photo == "" || upRes.Server == 0 || upRes.Hash == "" {
			return nil, fmt.Errorf("неожиданный ответ сервера загрузки фото: %s", string(body))
		}

		saveParams := url.Values{}
		saveParams.Set("group_id", strconv.Itoa(groupID))
		saveParams.Set("photo", upRes.Photo)
		saveParams.Set("server", strconv.Itoa(upRes.Server))
		saveParams.Set("hash", upRes.Hash)
		saveParams.Set("access_token", accessToken)
		saveParams.Set("v", apiVersion)

		rawSave, err := vkRequest("photos.saveWallPhoto", saveParams)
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

		p := photos[0]
		attachments = append(attachments, fmt.Sprintf("photo%d_%d", p.OwnerID, p.ID))
	}

	return attachments, nil
}

// postToGroupWall создаёт запись на стене сообщества.
func postToGroupWall(groupID int, token string, message string, attachments []string) (int, error) {
	ownerID := -groupID

	params := url.Values{}
	params.Set("owner_id", strconv.Itoa(ownerID))
	params.Set("from_group", "1")
	params.Set("message", message)
	params.Set("access_token", token)
	params.Set("v", apiVersion)
	if len(attachments) > 0 {
		params.Set("attachments", strings.Join(attachments, ","))
	}

	raw, err := vkRequest("wall.post", params)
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

// editGroupWallPost редактирует существующий пост.
func editGroupWallPost(groupID int, token string, postID int, message string, attachments []string) (int, error) {
	ownerID := -groupID

	params := url.Values{}
	params.Set("owner_id", strconv.Itoa(ownerID))
	params.Set("post_id", strconv.Itoa(postID))
	params.Set("message", message)
	params.Set("access_token", token)
	params.Set("v", apiVersion)
	if len(attachments) > 0 {
		params.Set("attachments", strings.Join(attachments, ","))
	}

	raw, err := vkRequest("wall.edit", params)
	if err != nil {
		return 0, err
	}

	// Пытаемся сначала распарсить как { "post_id": ... }
	var resp struct {
		PostID int `json:"post_id"`
	}
	if err := json.Unmarshal(raw, &resp); err == nil && resp.PostID != 0 {
		return resp.PostID, nil
	}

	// Иногда VK может вернуть просто 1
	var simple int
	if err := json.Unmarshal(raw, &simple); err == nil && simple == 1 {
		return postID, nil
	}

	// На всякий случай — считаем, что всё ок и возвращаем исходный post_id
	return postID, nil
}

type oauthResponse struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	ExpiresIn        int    `json:"expires_in"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

// refreshAccessToken обновляет access_token по refresh_token через VK ID.
func refreshAccessToken(refreshToken, clientID, clientSecret string) (string, string, int, error) {
	data := url.Values{}
	data.Set("grant_type", "refresh_token")
	data.Set("refresh_token", refreshToken)
	data.Set("client_id", clientID)
	data.Set("client_secret", clientSecret)

	req, err := http.NewRequest("POST", vkOAuthTokenURL, strings.NewReader(data.Encode()))
	if err != nil {
		return "", "", 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	client := &http.Client{Timeout: 15 * time.Second}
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

func main() {
	// Опционально подгружаем .env (как в python-версии с load_dotenv)
	_ = godotenv.Load()

	var message string
	var messageFile string
	var images stringSlice
	var attachmentsCLI stringSlice
	var editPostID int

	flag.StringVar(&message, "m", "", "Текст поста (одной строкой).")
	flag.StringVar(&message, "message", "", "Текст поста (одной строкой).")

	flag.StringVar(&messageFile, "f", "", "Путь к файлу с текстом поста (UTF-8).")
	flag.StringVar(&messageFile, "message-file", "", "Путь к файлу с текстом поста (UTF-8).")

	flag.Var(&images, "i", "Путь к картинке или URL (можно указать несколько раз).")
	flag.Var(&images, "image", "Путь к картинке или URL (можно указать несколько раз).")

	flag.Var(&attachmentsCLI, "a", "Готовая строка вложения VK (можно указать несколько раз).")
	flag.Var(&attachmentsCLI, "attachment", "Готовая строка вложения VK (можно указать несколько раз).")

	flag.IntVar(&editPostID, "edit", 0, "Редактировать существующий пост с указанным post_id вместо создания нового.")

	flag.Parse()

	if message != "" && messageFile != "" {
		fmt.Fprintln(os.Stderr, "Используй либо --message, либо --message-file, но не оба сразу.")
		os.Exit(1)
	}

	if message == "" && messageFile == "" {
		fmt.Fprintln(os.Stderr, "Нужно указать --message или --message-file.")
		os.Exit(1)
	}

	if message == "" && messageFile != "" {
		data, err := os.ReadFile(messageFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Ошибка при чтении текста поста: %v\n", err)
			os.Exit(1)
		}
		message = string(data)
	}

	message = strings.TrimSpace(message)
	if message == "" {
		fmt.Fprintln(os.Stderr, "Ошибка: текст поста пустой.")
		os.Exit(1)
	}

	groupIDStr := os.Getenv("VK_GROUP_ID")
	groupToken := os.Getenv("VK_GROUP_TOKEN")
	refreshToken := os.Getenv("VK_USER_TOKEN") // ВНИМАНИЕ: это refresh_token
	oauthClientID := os.Getenv("VK_OAUTH_CLIENT_ID")
	oauthClientSecret := os.Getenv("VK_OAUTH_CLIENT_SECRET")
	userAccessToken := os.Getenv("VK_ACCESS_TOKEN")

	if groupIDStr == "" {
		fmt.Fprintln(os.Stderr,
			"Ошибка: не задан VK_GROUP_ID.\n"+
				"Создай .env или выставь переменные окружения, например:\n"+
				"  export VK_GROUP_ID=12345678\n")
		os.Exit(1)
	}

	groupID, err := strconv.Atoi(groupIDStr)
	if err != nil || groupID <= 0 {
		fmt.Fprintf(os.Stderr,
			"Ошибка: VK_GROUP_ID должен быть положительным числом, сейчас: %q\n",
			groupIDStr)
		os.Exit(1)
	}

	attachments := make([]string, 0, len(attachmentsCLI))
	attachments = append(attachments, attachmentsCLI...)

	// ensureUserAccessToken — почти полная копия python-логики
	ensureUserAccessToken := func(reason string) (string, error) {
		if userAccessToken != "" {
			return userAccessToken, nil
		}
		if refreshToken == "" {
			return "", fmt.Errorf(
				"Нужен VK_USER_TOKEN (refresh_token), чтобы %s. Сейчас VK_USER_TOKEN не задан.",
				reason,
			)
		}
		if oauthClientID == "" || oauthClientSecret == "" {
			return "", fmt.Errorf(
				"Нужны VK_OAUTH_CLIENT_ID и VK_OAUTH_CLIENT_SECRET, чтобы %s. "+
					"Сейчас один из них не задан.",
				reason,
			)
		}

		accessToken, newRefresh, _, err := refreshAccessToken(
			refreshToken,
			oauthClientID,
			oauthClientSecret,
		)
		if err != nil {
			return "", err
		}
		userAccessToken = accessToken

		if newRefresh != "" && newRefresh != refreshToken {
			fmt.Fprintf(os.Stderr,
				"ВНИМАНИЕ: VK выдал новый refresh_token. "+
					"Обнови VK_USER_TOKEN в своём .env на значение ниже:\n%s\n\n",
				newRefresh)
			refreshToken = newRefresh
		}

		return userAccessToken, nil
	}

	var accessTokenForUpload string

	// Как в python-версии: если есть картинки ИЛИ редактирование — тянем user access_token
	if len(images) > 0 || editPostID != 0 {
		at, err := ensureUserAccessToken("загрузить изображения в пост")
		if err != nil {
			fmt.Fprintf(os.Stderr,
				"Ошибка: нет VK_GROUP_TOKEN и не удалось получить user access_token "+
					"по VK_USER_TOKEN (refresh_token).\nДетали: %v\n",
				err)
			os.Exit(1)
		}
		accessTokenForUpload = at
	}

	if len(images) > 0 {
		uploaded, err := uploadPhotosForWall(groupID, accessTokenForUpload, images)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Ошибка при загрузке изображений: %v\n", err)
			os.Exit(1)
		}
		attachments = append(attachments, uploaded...)
	}

	// Токен для wall.post / wall.edit
	wallToken := ""
	if groupToken != "" {
		wallToken = groupToken
	} else if userAccessToken != "" {
		wallToken = userAccessToken
	}

	if wallToken == "" {
		at, err := ensureUserAccessToken("вызвать wall.post / wall.edit")
		if err != nil {
			fmt.Fprintf(os.Stderr,
				"Ошибка: нет VK_GROUP_TOKEN и не удалось получить user access_token "+
					"по VK_USER_TOKEN (refresh_token).\nДетали: %v\n",
				err)
			os.Exit(1)
		}
		wallToken = at
	}

	if wallToken == "" {
		fmt.Fprintln(os.Stderr,
			"Ошибка: нет ни VK_GROUP_TOKEN, ни рабочего VK_USER_TOKEN (refresh_token). "+
				"Невозможно вызвать wall.post / wall.edit.")
		os.Exit(1)
	}

	// Постинг / редактирование
	if editPostID != 0 {
		tokenForEdit := wallToken
		if accessTokenForUpload != "" {
			tokenForEdit = accessTokenForUpload
		}

		postID, err := editGroupWallPost(groupID, tokenForEdit, editPostID, message, attachments)
		if err != nil {
			var vkErr *VkApiError
			if errors.As(err, &vkErr) {
				fmt.Fprintf(os.Stderr, "VK API вернул ошибку: %v\n", vkErr)
			} else {
				fmt.Fprintf(os.Stderr, "Сетевая ошибка при обращении к VK API: %v\n", err)
			}
			os.Exit(1)
		}
		fmt.Printf("Пост успешно отредактирован: https://vk.com/wall-%d_%d\n", groupID, postID)
	} else {
		postID, err := postToGroupWall(groupID, wallToken, message, attachments)
		if err != nil {
			var vkErr *VkApiError
			if errors.As(err, &vkErr) {
				fmt.Fprintf(os.Stderr, "VK API вернул ошибку: %v\n", vkErr)
			} else {
				fmt.Fprintf(os.Stderr, "Сетевая ошибка при обращении к VK API: %v\n", err)
			}
			os.Exit(1)
		}
		fmt.Printf("Пост успешно создан: https://vk.com/wall-%d_%d\n", groupID, postID)
	}
}
