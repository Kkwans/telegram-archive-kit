package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gotd/td/session"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/dcs"
	"github.com/gotd/td/telegram/query/dialogs"
	"github.com/gotd/td/tg"

	takapp "telegramarchivekit/internal/app"
	"telegramarchivekit/internal/platform"
)

// OnlineChat is one Telegram dialog as seen through the existing tdl session.
// Avatars are intentionally not embedded here: fetching hundreds of photos
// would be slow and rate-limited, so the list uses deterministic initials.
type OnlineChat struct {
	Peer            string `json:"peer"`
	ID              int64  `json:"id"`
	Type            string `json:"type"`
	Name            string `json:"name"`
	Username        string `json:"username,omitempty"`
	HasPhoto        bool   `json:"hasPhoto"`
	AccessHash      int64  `json:"accessHash,omitempty"`
	Avatar          string `json:"avatar,omitempty"`
	LastMessage     string `json:"lastMessage,omitempty"`
	LastKind        string `json:"lastKind,omitempty"`
	LastMessageID   int    `json:"lastMessageId,omitempty"`
	LastDate        int64  `json:"lastDate,omitempty"`
	Unread          int    `json:"unread,omitempty"`
	Pinned          bool   `json:"pinned,omitempty"`
	Archived        bool   `json:"archived,omitempty"`
	Contact         bool   `json:"contact,omitempty"`
	Muted           bool   `json:"muted,omitempty"`
	LocalSlug       string `json:"localSlug,omitempty"`
	LocalMessages   int    `json:"localMessages,omitempty"`
	LocalMedia      int    `json:"localMedia,omitempty"`
	LocalUpdatedAt  string `json:"localUpdatedAt,omitempty"`
	ArchivedLocally bool   `json:"archivedLocally,omitempty"`
	// IsOwner is nil when a legacy cache or a minimal Telegram entity does not
	// provide reliable ownership information.
	IsOwner *bool `json:"isOwner,omitempty"`
}

// OnlineFolder mirrors one of the user's own Telegram chat folders. Peers are
// resolved keys from the current dialog snapshot, so the frontend can filter
// without depending on the folder's rule flags.
type OnlineFolder struct {
	ID       int      `json:"id"`
	Title    string   `json:"title"`
	Emoticon string   `json:"emoticon,omitempty"`
	Peers    []string `json:"peers"`
}

type OnlineChatsDTO struct {
	libraryKey      string
	sessionRevision uint64
	Chats           []OnlineChat   `json:"chats"`
	Folders         []OnlineFolder `json:"folders,omitempty"`
	FetchedAt       int64          `json:"fetchedAt"`
	AccountKey      string         `json:"accountKey,omitempty"`
	Source          string         `json:"source,omitempty"`
	Error           string         `json:"error,omitempty"`
}

type avatarRef struct {
	peer    tg.InputPeerClass
	photoID int64
}

type onlineEnvelope struct {
	LibraryKey string         `json:"libraryKey,omitempty"`
	Chats      []OnlineChat   `json:"chats"`
	Folders    []OnlineFolder `json:"folders,omitempty"`
	FetchedAt  int64          `json:"fetchedAt"`
}

// preparedExport keeps the history pages fetched by the preview step so the
// confirmed export does not hit Telegram a second time.
type preparedExport struct {
	ns        string
	peer      string
	chat      OnlineChat
	messages  []map[string]any
	media     int
	createdAt time.Time
}

// OnlineService reads the tdl bbolt session without writing it back. It is
// deliberately read-only: tdl remains the sole owner of the auth key.
type OnlineService struct {
	dir        string
	mu         sync.Mutex
	networkMu  sync.Mutex
	revisions  map[string]uint64
	libraryKey func() string
	refs       map[string]avatarRef
	refsNS     string
	chats      map[string]OnlineChat

	prepMu   sync.Mutex
	prepared map[string]preparedExport
}

func NewOnlineService(configDir string) *OnlineService {
	return &OnlineService{
		dir:      configDir,
		refs:     make(map[string]avatarRef),
		chats:    make(map[string]OnlineChat),
		prepared: make(map[string]preparedExport),
	}
}

func (s *OnlineService) path(ns string) string {
	return filepath.Join(s.dir, "online-chats-"+profileKey(ns)+".json")
}

func (s *OnlineService) CachedChat(ns, peer string) (OnlineChat, bool) {
	cached := s.Cached(ns)
	if cached == nil {
		return OnlineChat{}, false
	}
	for _, chat := range cached.Chats {
		if chat.Peer == peer {
			return chat, true
		}
	}
	return OnlineChat{}, false
}

func (s *OnlineService) Chat(ns, peer string) (OnlineChat, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refsNS != ns {
		return OnlineChat{}, false
	}
	chat, ok := s.chats[peer]
	return chat, ok
}

// ChatByID resolves a Telegram numeric id (the same id stored in a local
// workspace) back to the live dialog entry.
func (s *OnlineService) ChatByID(ns string, id int64) (OnlineChat, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refsNS != ns {
		return OnlineChat{}, false
	}
	for _, chat := range s.chats {
		if chat.ID == id {
			return chat, true
		}
	}
	return OnlineChat{}, false
}

// Chats returns a snapshot of the in-memory dialog list. It is used to match
// official ChatExport workspaces (which have no numeric id) back to Telegram.
func (s *OnlineService) Chats(ns string) []OnlineChat {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refsNS != ns {
		return nil
	}
	out := make([]OnlineChat, 0, len(s.chats))
	for _, chat := range s.chats {
		out = append(out, chat)
	}
	return out
}

func (s *OnlineService) Cached(ns string) *OnlineChatsDTO {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := os.ReadFile(s.path(ns))
	if err != nil {
		return nil
	}
	var env onlineEnvelope
	if json.Unmarshal(b, &env) != nil || env.Chats == nil {
		return nil
	}
	return &OnlineChatsDTO{Chats: env.Chats, Folders: env.Folders, FetchedAt: env.FetchedAt, Source: "cache",
		libraryKey: env.LibraryKey, sessionRevision: s.revisions[ns]}
}

func (s *OnlineService) revision(ns string) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revisions[ns]
}

func (s *OnlineService) Clear(ns string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.revisions == nil {
		s.revisions = make(map[string]uint64)
	}
	s.revisions[ns]++
	if s.dir != "" {
		_ = os.Remove(s.path(ns))
	}
	if s.refsNS == ns {
		s.refsNS = ""
		clear(s.refs)
		clear(s.chats)
	}
	s.prepMu.Lock()
	defer s.prepMu.Unlock()
	for token, item := range s.prepared {
		if item.ns == ns {
			delete(s.prepared, token)
		}
	}
}

func (s *OnlineService) saveCache(ns string, dto OnlineChatsDTO) {
	if s.dir == "" {
		return
	}
	if err := os.MkdirAll(s.dir, 0755); err != nil {
		return
	}
	if dto.libraryKey == "" && s.libraryKey != nil && dto.Source == "" {
		dto.libraryKey = s.libraryKey()
	}
	b, err := json.MarshalIndent(onlineEnvelope{LibraryKey: dto.libraryKey, Chats: dto.Chats, Folders: dto.Folders, FetchedAt: dto.FetchedAt}, "", "  ")
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.revisions[ns] != dto.sessionRevision {
		return
	}
	_ = platform.AtomicWriteFile(s.path(ns), b, 0600)
}

func (s *OnlineService) Fetch(ctx context.Context, ns, proxy string, timeout time.Duration) (OnlineChatsDTO, error) {
	revision := s.revision(ns)
	s.networkMu.Lock()
	defer s.networkMu.Unlock()

	blob, app, err := readTdlSession(ns)
	if err != nil {
		return OnlineChatsDTO{}, err
	}
	storage := &session.StorageMemory{}
	if err := storage.StoreSession(ctx, blob); err != nil {
		return OnlineChatsDTO{}, err
	}
	if timeout < 10*time.Second {
		timeout = 30 * time.Second
	}
	if timeout > 60*time.Second {
		timeout = 60 * time.Second
	}
	appID, appHash := appCredentials(app)
	client := telegram.NewClient(appID, appHash, telegram.Options{
		SessionStorage: storage,
		Resolver:       dcs.Plain(dcs.PlainOptions{Dial: proxyDialer(proxy)}),
		NoUpdates:      true,
		DialTimeout:    8 * time.Second,
	})

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	seen := make(map[string]bool)
	chats := make([]OnlineChat, 0, 256)
	folders := make([]OnlineFolder, 0, 8)
	refs := make(map[string]avatarRef, 64)
	err = client.Run(runCtx, func(ctx context.Context) error {
		for _, folder := range []int{0, 1} {
			iter := dialogs.NewQueryBuilder(client.API()).
				GetDialogs().
				BatchSize(100).
				FolderID(folder).
				Iter()
			for iter.Next(ctx) {
				dto, ref, ok := mapDialog(iter.Value())
				if !ok || seen[dto.Peer] {
					continue
				}
				seen[dto.Peer] = true
				if ref.peer != nil {
					refs[dto.Peer] = ref
				}
				chats = append(chats, dto)
				if len(chats) >= 2000 {
					break
				}
			}
			if err := iter.Err(); err != nil {
				return err
			}
		}
		sort.SliceStable(chats, func(i, j int) bool {
			if chats[i].Pinned != chats[j].Pinned {
				return chats[i].Pinned
			}
			return chats[i].LastDate > chats[j].LastDate
		})
		// Folders are a separate request; a failure here must not hide the
		// dialog list, so errors are intentionally ignored.
		if filters, ferr := client.API().MessagesGetDialogFilters(ctx); ferr == nil && filters != nil {
			folders = mapFolders(filters.Filters, chats)
		}
		return nil
	})
	if err != nil {
		return OnlineChatsDTO{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if revision != s.revisions[ns] {
		return OnlineChatsDTO{}, errors.New("账号已变更，请重新刷新聊天列表")
	}
	s.refs = refs
	s.refsNS = ns
	s.chats = make(map[string]OnlineChat, len(chats))
	for _, chat := range chats {
		s.chats[chat.Peer] = chat
	}
	return OnlineChatsDTO{Chats: chats, Folders: folders, FetchedAt: time.Now().UnixMilli(), Source: "live", sessionRevision: revision}, nil
}

// mapFolders converts Telegram dialog filters into peer key lists. Explicitly
// included peers and the common rule flags are both supported; shared chat
// lists and the implicit "all/archive" filters are skipped.
func mapFolders(filters []tg.DialogFilterClass, chats []OnlineChat) []OnlineFolder {
	out := make([]OnlineFolder, 0, len(filters))
	seen := make(map[int]bool, len(filters))
	for _, raw := range filters {
		filter, ok := raw.(*tg.DialogFilter)
		if !ok || filter.ID <= 1 || seen[filter.ID] {
			continue
		}
		seen[filter.ID] = true
		explicit := make(map[string]bool, len(filter.PinnedPeers)+len(filter.IncludePeers))
		for _, p := range filter.PinnedPeers {
			if key := inputPeerKey(p); key != "" {
				explicit[key] = true
			}
		}
		for _, p := range filter.IncludePeers {
			if key := inputPeerKey(p); key != "" {
				explicit[key] = true
			}
		}
		excluded := make(map[string]bool, len(filter.ExcludePeers))
		for _, p := range filter.ExcludePeers {
			if key := inputPeerKey(p); key != "" {
				excluded[key] = true
			}
		}
		peers := make([]string, 0, len(explicit))
		for _, chat := range chats {
			if excluded[chat.Peer] {
				continue
			}
			include := explicit[chat.Peer]
			if !include && !folderRuleMatch(filter, chat) {
				continue
			}
			if !include && filter.ExcludeArchived && chat.Archived {
				continue
			}
			if !include && filter.ExcludeMuted && chat.Muted {
				continue
			}
			peers = append(peers, chat.Peer)
		}
		title := strings.TrimSpace(filter.Title.Text)
		if title == "" {
			title = fmt.Sprintf("分组 %d", filter.ID)
		}
		out = append(out, OnlineFolder{ID: filter.ID, Title: title, Emoticon: filter.Emoticon, Peers: peers})
	}
	return out
}

func folderRuleMatch(filter *tg.DialogFilter, chat OnlineChat) bool {
	switch chat.Type {
	case "bot":
		return filter.Bots
	case "private":
		return (filter.Contacts && chat.Contact) || (filter.NonContacts && !chat.Contact)
	case "group":
		return filter.Groups
	case "channel":
		return filter.Broadcasts
	default:
		return false
	}
}

func inputPeerKey(peer tg.InputPeerClass) string {
	switch p := peer.(type) {
	case *tg.InputPeerUser:
		return "user:" + strconv.FormatInt(p.UserID, 10)
	case *tg.InputPeerChat:
		return "chat:" + strconv.FormatInt(p.ChatID, 10)
	case *tg.InputPeerChannel:
		return "channel:" + strconv.FormatInt(p.ChannelID, 10)
	default:
		return ""
	}
}

// FetchAvatars downloads a small set of profile photos in parallel. The list
// renders immediately with initials, then the first screenful gets real photos.
func (s *OnlineService) FetchAvatars(ctx context.Context, ns, proxy string, peers []string, timeout time.Duration) (map[string]string, error) {
	revision := s.revision(ns)
	s.networkMu.Lock()
	defer s.networkMu.Unlock()
	out := make(map[string]string, len(peers))
	s.mu.Lock()
	if len(peers) == 0 || s.refsNS != ns || revision != s.revisions[ns] {
		s.mu.Unlock()
		return out, nil
	}
	refs := make(map[string]avatarRef, len(peers))
	for _, peer := range peers {
		if ref, ok := s.refs[peer]; ok {
			refs[peer] = ref
		}
	}
	s.mu.Unlock()
	if cached := s.Cached(ns); cached != nil {
		wanted := make(map[string]bool, len(peers))
		for _, peer := range peers {
			wanted[peer] = true
		}
		for _, chat := range cached.Chats {
			if wanted[chat.Peer] && chat.Avatar != "" {
				out[chat.Peer] = chat.Avatar
			}
		}
	}
	for peer := range out {
		delete(refs, peer)
	}
	if len(refs) == 0 {
		return out, nil
	}
	blob, app, err := readTdlSession(ns)
	if err != nil {
		return out, err
	}
	storage := &session.StorageMemory{}
	if err := storage.StoreSession(ctx, blob); err != nil {
		return out, err
	}
	if timeout < 10*time.Second {
		timeout = 30 * time.Second
	}
	if timeout > 60*time.Second {
		timeout = 60 * time.Second
	}
	appID, appHash := appCredentials(app)
	client := telegram.NewClient(appID, appHash, telegram.Options{
		SessionStorage: storage,
		Resolver:       dcs.Plain(dcs.PlainOptions{Dial: proxyDialer(proxy)}),
		NoUpdates:      true,
		DialTimeout:    8 * time.Second,
	})
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var mu sync.Mutex
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	err = client.Run(runCtx, func(ctx context.Context) error {
		for peer, ref := range refs {
			wg.Add(1)
			go func(peer string, ref avatarRef) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}
				if avatar := downloadAvatar(ctx, client, ref); avatar != "" {
					mu.Lock()
					out[peer] = avatar
					mu.Unlock()
				}
			}(peer, ref)
		}
		wg.Wait()
		return nil
	})
	if err != nil {
		return out, err
	}
	if s.revision(ns) != revision {
		return nil, errors.New("账号已变更，请重新刷新头像")
	}
	if cached := s.Cached(ns); cached != nil && cached.sessionRevision == revision && len(out) > 0 {
		for i := range cached.Chats {
			if avatar, ok := out[cached.Chats[i].Peer]; ok {
				cached.Chats[i].Avatar = avatar
			}
		}
		s.saveCache(ns, *cached)
	}
	return out, nil
}

func downloadAvatar(ctx context.Context, client *telegram.Client, ref avatarRef) string {
	if ref.peer == nil || ref.photoID == 0 {
		return ""
	}
	var buf bytes.Buffer
	loc := &tg.InputPeerPhotoFileLocation{
		Peer:    ref.peer,
		PhotoID: ref.photoID,
	}
	if _, err := client.Download(loc).Stream(ctx, &buf); err != nil || buf.Len() < 256 {
		return ""
	}
	data := buf.Bytes()
	mime := http.DetectContentType(data)
	if !strings.HasPrefix(mime, "image/") {
		return ""
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
}

func mapDialog(elem dialogs.Elem) (OnlineChat, avatarRef, bool) {
	dialog, ok := elem.Dialog.(*tg.Dialog)
	if !ok {
		return OnlineChat{}, avatarRef{}, false
	}
	out := OnlineChat{
		Pinned: dialog.Pinned,
		Unread: dialog.UnreadCount,
	}
	if dialog.NotifySettings.MuteUntil > int(time.Now().Unix()) {
		out.Muted = true
	}
	if folder, ok := dialog.GetFolderID(); ok && folder == 1 {
		out.Archived = true
	}
	out.LastMessageID = dialog.TopMessage

	var ref avatarRef
	switch peer := elem.Peer.(type) {
	case *tg.InputPeerUser:
		user, ok := elem.Entities.User(peer.UserID)
		if !ok {
			return OnlineChat{}, avatarRef{}, false
		}
		out.Peer = "user:" + strconv.FormatInt(user.ID, 10)
		out.ID = user.ID
		out.Type = "private"
		out.AccessHash = user.AccessHash
		out.Contact = user.Contact
		if user.Bot {
			out.Type = "bot"
		}
		out.Name = strings.TrimSpace(strings.TrimSpace(user.FirstName) + " " + strings.TrimSpace(user.LastName))
		if out.Name == "" {
			out.Name = strings.TrimSpace(user.Username)
		}
		if out.Name == "" {
			out.Name = "用户 " + strconv.FormatInt(user.ID, 10)
		}
		out.Username = user.Username
		switch photo := user.Photo.(type) {
		case *tg.UserProfilePhoto:
			out.HasPhoto = true
			ref = avatarRef{peer: peer, photoID: photo.PhotoID}
		}
	case *tg.InputPeerChat:
		chat, ok := elem.Entities.Chat(peer.ChatID)
		if !ok {
			return OnlineChat{}, avatarRef{}, false
		}
		out.Peer = "chat:" + strconv.FormatInt(chat.ID, 10)
		out.ID = chat.ID
		out.Type = "group"
		out.IsOwner = knownOwnership(chat.Creator)
		out.Name = strings.TrimSpace(chat.Title)
		if out.Name == "" {
			out.Name = "群组 " + strconv.FormatInt(chat.ID, 10)
		}
		switch photo := chat.Photo.(type) {
		case *tg.ChatPhoto:
			out.HasPhoto = true
			ref = avatarRef{peer: peer, photoID: photo.PhotoID}
		}
	case *tg.InputPeerChannel:
		ch, ok := elem.Entities.Channel(peer.ChannelID)
		if !ok {
			return OnlineChat{}, avatarRef{}, false
		}
		out.Peer = "channel:" + strconv.FormatInt(ch.ID, 10)
		out.ID = ch.ID
		out.Type = "group"
		// A minimal channel constructor does not carry authoritative creator
		// status, even when the flag happens to be present.
		if !ch.Min {
			out.IsOwner = knownOwnership(ch.Creator)
		}
		out.AccessHash = ch.AccessHash
		if ch.Broadcast {
			out.Type = "channel"
		}
		out.Name = strings.TrimSpace(ch.Title)
		if out.Name == "" {
			out.Name = "频道 " + strconv.FormatInt(ch.ID, 10)
		}
		out.Username = ch.Username
		switch photo := ch.Photo.(type) {
		case *tg.ChatPhoto:
			out.HasPhoto = true
			ref = avatarRef{peer: peer, photoID: photo.PhotoID}
		}
	default:
		return OnlineChat{}, avatarRef{}, false
	}

	out.LastMessage, out.LastKind, out.LastDate = summarizeLast(elem.Last)
	return out, ref, true
}

func knownOwnership(creator bool) *bool {
	return &creator
}

func summarizeLast(m tg.NotEmptyMessage) (text, kind string, date int64) {
	switch msg := m.(type) {
	case *tg.Message:
		date = int64(msg.Date)
		text = collapse(msg.Message)
		kind = "text"
		if msg.Media != nil {
			kind = mediaKind(msg.Media)
			if text == "" {
				text = mediaLabel(kind)
			}
		}
		if text == "" {
			text = "空消息"
		}
	case *tg.MessageService:
		date = int64(msg.Date)
		text = "服务消息"
		kind = "service"
	}
	if utf8.RuneCountInString(text) > 140 {
		runes := []rune(text)
		text = string(runes[:140]) + "…"
	}
	return text, kind, date
}

func collapse(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func mediaKind(media tg.MessageMediaClass) string {
	switch m := media.(type) {
	case *tg.MessageMediaPhoto:
		return "image"
	case *tg.MessageMediaDocument:
		doc, ok := m.Document.(*tg.Document)
		if !ok {
			return "file"
		}
		var hasVideo, hasVoice, hasAudio, hasSticker, hasAnimated bool
		for _, attr := range doc.Attributes {
			switch a := attr.(type) {
			case *tg.DocumentAttributeVideo:
				hasVideo = true
			case *tg.DocumentAttributeAudio:
				if a.Voice {
					hasVoice = true
				} else {
					hasAudio = true
				}
			case *tg.DocumentAttributeSticker:
				hasSticker = true
			case *tg.DocumentAttributeAnimated:
				hasAnimated = true
			}
		}
		switch {
		case hasVoice:
			return "voice"
		case hasVideo:
			return "video"
		case hasAudio:
			return "audio"
		case hasSticker:
			return "sticker"
		case hasAnimated:
			return "gif"
		default:
			return "file"
		}
	case *tg.MessageMediaGeo, *tg.MessageMediaGeoLive:
		return "location"
	case *tg.MessageMediaContact:
		return "contact"
	case *tg.MessageMediaPoll:
		return "poll"
	case *tg.MessageMediaWebPage:
		return "link"
	default:
		return "file"
	}
}

func mediaLabel(kind string) string {
	switch kind {
	case "image":
		return "[图片]"
	case "video":
		return "[视频]"
	case "audio":
		return "[音频]"
	case "voice":
		return "[语音]"
	case "sticker":
		return "[贴纸]"
	case "gif":
		return "[动图]"
	case "location":
		return "[位置]"
	case "contact":
		return "[联系人]"
	case "poll":
		return "[投票]"
	case "link":
		return "[链接]"
	default:
		return "[文件]"
	}
}

// OnlineChats fetches the live list, annotates it with local archive state and
// falls back to the last successful snapshot when Telegram is unreachable.
func (b *Bridge) OnlineChats(timeout int) (result OnlineChatsDTO, resultErr error) {
	info := b.facade.AccountInfo()
	ns := info.Namespace
	revision := b.online.revision(ns)
	defer func() {
		if revision != b.online.revision(ns) || ns != b.facade.TdlNamespace() {
			result, resultErr = OnlineChatsDTO{}, errors.New("当前账号已更改，请重新刷新在线聊天")
		}
	}()
	accountKey := profileKey(ns)
	if b.facade.Running() {
		if cached := b.online.Cached(ns); cached != nil {
			cached.Error = "下载任务正在运行，显示上次在线快照"
			cached.AccountKey = accountKey
			b.annotateOnlineLocal(cached)
			return *cached, nil
		}
		return OnlineChatsDTO{}, errors.New("下载任务正在运行，请稍后刷新在线列表")
	}
	if !info.HasSessionFile {
		if cached := b.online.Cached(ns); cached != nil {
			cached.Error = "当前 Telegram 会话不可用，显示上次保存的聊天列表"
			cached.AccountKey = accountKey
			b.annotateOnlineLocal(cached)
			return *cached, nil
		}
		return OnlineChatsDTO{}, errors.New("当前没有 Telegram 会话，请先登录")
	}
	dto, err := b.online.Fetch(context.Background(), ns, b.facade.EffectiveProxy(), time.Duration(timeout)*time.Second)
	if err != nil {
		if cached := b.online.Cached(ns); cached != nil {
			_, message := classifyProfileError(err)
			cached.Error = "在线列表刷新失败，显示上次快照：" + message
			cached.AccountKey = accountKey
			b.annotateOnlineLocal(cached)
			return *cached, nil
		}
		return OnlineChatsDTO{}, err
	}
	// Reuse profile photos from the last snapshot so the first screen does
	// not pay the network cost again on every visit.
	if cached := b.online.Cached(ns); cached != nil {
		avatars := make(map[string]string, len(cached.Chats))
		for _, c := range cached.Chats {
			if c.Avatar != "" {
				avatars[c.Peer] = c.Avatar
			}
		}
		for i := range dto.Chats {
			if dto.Chats[i].Avatar == "" {
				dto.Chats[i].Avatar = avatars[dto.Chats[i].Peer]
			}
		}
	}
	b.annotateOnlineLocal(&dto)
	dto.AccountKey = accountKey
	b.online.saveCache(ns, dto)
	return dto, nil
}

func (b *Bridge) OnlineChatsCached() *OnlineChatsDTO {
	ns := b.facade.TdlNamespace()
	cached := b.online.Cached(ns)
	if cached == nil {
		return nil
	}
	cached.AccountKey = profileKey(ns)
	// The fast path is local to the library that produced the snapshot.
	// Old or cross-library snapshots retain only Telegram-side facts until
	// their current workspace associations have been verified.
	if cached.libraryKey != b.facade.LibraryKey() || b.facade.ManagedRemoteUnavailable() {
		b.annotateOnlineLocal(cached)
	}
	if cached.sessionRevision != b.online.revision(ns) || ns != b.facade.TdlNamespace() {
		return nil
	}
	return cached
}

func (b *Bridge) OnlineAvatars(peers []string, timeout int) (map[string]string, error) {
	info := b.facade.AccountInfo()
	return b.online.FetchAvatars(context.Background(), info.Namespace, b.facade.EffectiveProxy(), peers, time.Duration(timeout)*time.Second)
}

func onlineMatchesLocalType(chat OnlineChat, localType string) bool {
	kind := chat.Type
	if kind == "" {
		switch {
		case strings.HasPrefix(chat.Peer, "user:"):
			kind = "private"
		case strings.HasPrefix(chat.Peer, "chat:"):
			kind = "group"
		case strings.HasPrefix(chat.Peer, "channel:"):
			// A channel peer may be a supergroup. In either case it is not a private chat.
			return takapp.CompatibleChatTypes("group", localType) || takapp.CompatibleChatTypes("channel", localType)
		}
	}
	return takapp.CompatibleChatTypes(kind, localType)
}

func (b *Bridge) annotateOnlineLocal(dto *OnlineChatsDTO) {
	if dto == nil {
		return
	}
	byID := make(map[string][]takapp.ChatDTO, len(dto.Chats))
	byName := make(map[string][]takapp.ChatDTO)
	local, err := b.facade.LibraryChats()
	dto.libraryKey = ""
	if err == nil && local.LibraryKey == b.facade.LibraryKey() {
		dto.libraryKey = local.LibraryKey
	} else {
		local.Chats = nil
	}
	for _, c := range local.Chats {
		if strings.TrimSpace(c.ID) != "" {
			id := strings.TrimSpace(c.ID)
			byID[id] = append(byID[id], c)
			continue
		}
		// Only ID-less legacy official exports may participate in title fallback.
		if name := normalizeChatTitle(c.Name); name != "" {
			byName[name] = append(byName[name], c)
		}
	}
	onlineNames := make(map[string]int)
	for _, c := range dto.Chats {
		if name := normalizeChatTitle(c.Name); name != "" {
			onlineNames[name]++
		}
	}
	for i := range dto.Chats {
		var c takapp.ChatDTO
		matches := 0
		candidates := byID[strconv.FormatInt(dto.Chats[i].ID, 10)]
		for _, candidate := range candidates {
			if onlineMatchesLocalType(dto.Chats[i], candidate.Type) {
				c = candidate
				matches++
			}
		}
		ok := matches == 1
		if !ok {
			c = takapp.ChatDTO{}
		}
		if len(candidates) == 0 {
			// Official ChatExports have no Telegram id. A unique title is the
			// only safe fallback; ambiguous titles remain unmatched.
			name := normalizeChatTitle(dto.Chats[i].Name)
			if name != "" && onlineNames[name] == 1 && len(byName[name]) == 1 && onlineMatchesLocalType(dto.Chats[i], byName[name][0].Type) {
				c, ok = byName[name][0], true
			}
		}
		dto.Chats[i].LocalSlug = c.Slug
		dto.Chats[i].LocalMessages = c.Messages
		dto.Chats[i].LocalMedia = c.Media
		dto.Chats[i].LocalUpdatedAt = c.UpdatedAt
		dto.Chats[i].ArchivedLocally = ok
	}
}
