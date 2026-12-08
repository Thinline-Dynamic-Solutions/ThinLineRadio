// Copyright (C) 2019-2024 Chrystian Huot <chrystian@huot.qc.ca>
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.
//
// You should have received a copy of the GNU General Public License
// along with this program.  If not, see <http://www.gnu.org/licenses/>

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

type Client struct {
	User        *User
	AuthCount   int
	Controller  *Controller
	Conn        *websocket.Conn
	Send        chan *Message
	IsAdmin     bool // Set to true when authenticated with admin token
	// BypassPlaybackSearchACL skips user/group filtering in Calls.Search (admin HTTP API only).
	BypassPlaybackSearchACL bool
	PinExpired              bool // Set to true when user's PIN is expired
	BacklogSent bool // Set to true after initial backlog has been sent (prevents resending on channel toggle)
	Systems     []System
	GroupsData  []Group
	GroupsMap   GroupsMap
	TagsData    []Tag
	TagsMap     TagsMap
	Livefeed    *Livefeed
	SystemsMap  SystemsMap
	request     *http.Request
	FCMToken    string // Set via the "FCM" WS command; links this session to a push token.
	// ListenLink is the share link (?link=token) this connection opened with.
	ListenLink *ListenLink
	// visitId is the listenerVisits row for this socket, 0 if it was not recorded.
	visitId int64
	// ConnectedAt is set when the client is registered in Clients.Map.
	ConnectedAt time.Time

	// DownloadTimestamps tracks when each audio download was requested by this
	// client, used for sliding-window rate limiting.
	DownloadTimestamps []time.Time
	downloadMu         sync.Mutex

	// EmitDedupe suppresses repeat livefeed streams when the same PTT lands as
	// separate calls on different talkgroups (universal; any system).
	EmitDedupe EmitDedupe
}

// IsDownloadRateLimited returns true if the client has exceeded the configured
// download rate limit within the rolling window. It also prunes expired entries.
func (client *Client) IsDownloadRateLimited() bool {
	if client.Controller == nil {
		return false
	}
	maxDownloads := client.Controller.Options.MaxDownloadsPerWindow
	windowMinutes := client.Controller.Options.DownloadWindowMinutes
	if maxDownloads == 0 || windowMinutes == 0 {
		return false
	}

	client.downloadMu.Lock()
	defer client.downloadMu.Unlock()

	now := time.Now()
	window := time.Duration(windowMinutes) * time.Minute
	cutoff := now.Add(-window)

	// Prune timestamps outside the window.
	valid := client.DownloadTimestamps[:0]
	for _, t := range client.DownloadTimestamps {
		if t.After(cutoff) {
			valid = append(valid, t)
		}
	}
	client.DownloadTimestamps = valid

	if uint(len(client.DownloadTimestamps)) >= maxDownloads {
		return true
	}

	client.DownloadTimestamps = append(client.DownloadTimestamps, now)
	return false
}

func (client *Client) Init(controller *Controller, request *http.Request, conn *websocket.Conn) error {
	const (
		// Dead sockets keep counting toward the user's connection limit until
		// this expires; three missed pings is enough to call it dead.
		pongWait   = 90 * time.Second
		pingPeriod = 30 * time.Second // Ping every 30 seconds to keep proxy/load balancer connections alive (common 2-minute timeout)
		writeWait  = 60 * time.Second // Increased from 10s to 1 minute for long imports
		// Restricted servers send no config until the PIN is accepted, so this
		// covers a listener sitting on the sign-in screen.
		configWait = 300 * time.Second
	)

	if conn == nil {
		return errors.New("client.init: no websocket connection")
	}

	if controller.Clients.Count() >= int(controller.Options.MaxClients) {
		conn.Close()
		return nil
	}

	client.User = nil
	client.PinExpired = false
	client.Controller = controller
	client.Conn = conn
	client.Livefeed = NewLivefeed()
	client.Send = make(chan *Message, 8192)
	client.request = request
	if request != nil && controller.ListenLinks != nil {
		client.ListenLink = controller.ListenLinks.Lookup(request.URL.Query().Get("link"), request.URL.Query().Get("pass"))
	}
	controller.noteListenerConnect(client)

	go func() {
		defer func() {
			// Save state for potential reconnection before unregistering
			if client.User != nil && client.Controller != nil && client.Controller.ReconnectionMgr != nil {
				client.Controller.ReconnectionMgr.SaveDisconnectedState(client)
			}

			// Send a disconnect push notification if the user has opted in, live feed
			// was active, AND this is a mobile client (FCMToken set). Web clients
			// (FCMToken empty) never trigger disconnect notifications.
			if client.User != nil && client.Controller != nil && client.FCMToken != "" && !client.Livefeed.IsAllOff() {
				user := client.User
				ctrl := client.Controller
				fcmToken := client.FCMToken
				var userSettings map[string]interface{}
				if user.Settings != "" {
					if err := json.Unmarshal([]byte(user.Settings), &userSettings); err == nil {
					if enabled, ok := userSettings["disconnectAlertPushEnabled"].(bool); ok && enabled {
						go func() {
							time.Sleep(10 * time.Second)
							ctrl.sendDisconnectPushNotificationToDevice(user, fcmToken)
						}()
					}
					}
				}
			}

			controller.noteListenerDisconnect(client)
			controller.Unregister <- client

			controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("listener disconnected from ip %s", client.GetRemoteAddr()))

			client.Conn.Close()
		}()

		if err := client.Conn.SetReadDeadline(time.Now().Add(pongWait)); err != nil {
			return
		}

		client.Conn.SetPongHandler(func(string) error {
			if err := client.Conn.SetReadDeadline(time.Now().Add(pongWait)); err != nil {
				return err
			}

			return nil
		})

		for {
			_, b, err := client.Conn.ReadMessage()
			if err != nil {
				// Log the error before closing
				if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseAbnormalClosure) {
					controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("websocket read error from ip %s: %v", client.GetRemoteAddr(), err))
				}
				return
			}

			message := &Message{}
			if err = message.FromJson(b); err != nil {
				controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("client.message.fromjson error from ip %s: %v", client.GetRemoteAddr(), err))
				log.Println(fmt.Errorf("client.message.fromjson: %v", err))
				continue
			}

			if err = client.Controller.ProcessMessage(client, message); err != nil {
				controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("client.processmessage error from ip %s: %v", client.GetRemoteAddr(), err))
				log.Println(fmt.Errorf("client.processmessage: %v", err))
				continue
			}
		}
	}()

	go func() {
		ticker := time.NewTicker(pingPeriod)

		timer := time.AfterFunc(configWait, func() {
			client.Conn.Close()
		})

		defer func() {
			client.Send = nil

			ticker.Stop()

			if timer != nil {
				timer.Stop()
			}

			client.Conn.Close()
		}()

		for {
			select {
			case message, ok := <-client.Send:
				if !ok {
					return
				}

				if message.Command == MessageCommandConfig {
					if timer != nil {
						timer.Stop()
						timer = nil

						controller.Register <- client

						controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("new listener from ip %s", client.GetRemoteAddr()))
					}
				}

			var b []byte
			var jsonErr error

			// When audio encryption is enabled and this is a call message, encrypt
			// the audio exactly once (sync.Once guards concurrent client goroutines)
			// and cache the wire bytes on the message so every listener reuses the
			// same ciphertext. Memory is freed when the last channel reference drops.
			if message.Command == MessageCommandCall && len(controller.AudioKey) == 32 {
				if call, ok := message.Payload.(*Call); ok {
					audioKey := controller.AudioKey
					message.encryptOnce.Do(func() {
						var enc []byte
						enc, jsonErr = call.MarshalJSONWithEncryption(audioKey)
						if jsonErr == nil {
							envelope := []any{message.Command, json.RawMessage(enc)}
							if message.Flag != nil && message.Flag != "" {
								envelope = append(envelope, message.Flag)
							}
							enc, jsonErr = json.Marshal(envelope)
						}
						if jsonErr == nil {
							message.encryptedJSON = enc
						}
					})
					b = message.encryptedJSON
				}
			}
			if b == nil && jsonErr == nil {
				b, jsonErr = message.ToJson()
			}

				if jsonErr != nil {
					controller.Logs.LogEvent(LogLevelError, fmt.Sprintf("client.message.tojson error for ip %s: %v", client.GetRemoteAddr(), jsonErr))
					log.Println(fmt.Errorf("client.message.tojson: %v", jsonErr))
				} else {
					if writeErr := client.Conn.SetWriteDeadline(time.Now().Add(writeWait)); writeErr != nil {
						controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("websocket set write deadline error for ip %s: %v", client.GetRemoteAddr(), writeErr))
						return
					}

					if writeErr := client.Conn.WriteMessage(websocket.TextMessage, b); writeErr != nil {
						controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("websocket write error for ip %s: %v", client.GetRemoteAddr(), writeErr))
						return
					}
				}

			case <-ticker.C:
				// Check if connection is still open before trying to ping
				if client.Conn == nil {
					return
				}

				if err := client.Conn.SetWriteDeadline(time.Now().Add(writeWait)); err != nil {
					controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("websocket set write deadline error for ping to ip %s: %v", client.GetRemoteAddr(), err))
					return
				}

				if err := client.Conn.WriteMessage(websocket.PingMessage, nil); err != nil {
					// Don't log "close sent" or "use of closed network connection" errors as warnings - they're expected when client disconnects
					errStr := err.Error()
					if !strings.Contains(errStr, "close sent") && !strings.Contains(errStr, "use of closed network connection") {
						controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("websocket ping error for ip %s: %v", client.GetRemoteAddr(), err))
					}
					return
				}
			}
		}
	}()

	return nil
}

func (client *Client) GetRemoteAddr() string {
	return GetRemoteAddr(client.request)
}

func (client *Client) SendConfig(groups *Groups, options *Options, systems *Systems, tags *Tags) {
	client.SystemsMap = systems.GetScopedSystems(client, groups, tags, options.SortTalkgroups)
	client.GroupsData = groups.GetGroupsData(&client.SystemsMap)
	client.GroupsMap = groups.GetGroupsMap(&client.SystemsMap)
	client.TagsData = tags.GetTagsData(&client.SystemsMap)
	client.TagsMap = tags.GetTagsMap(&client.SystemsMap)
	client.Livefeed.ScrubToScopedSystems(client.SystemsMap)

	// Get the user's group pricing options if user is authenticated and has a group
	var pricingOptions []PricingOption
	autoEnableNewTalkgroups := false
	features := AllFeaturesOn()
	freeListening := false
	upgradeAvailable := false
	adFreeExcluded := false
	if client.Controller != nil {
		features = client.Controller.featuresForClient(client)
		freeListening = client.User == nil && client.Controller.anonymousAllowed(client.ListenLink)
		upgradeAvailable = freeListening && client.Controller.UserGroups.HasPublicPaidRegistrationTier()
		if client.User != nil {
			adFreeExcluded = userAdFreeExcluded(client.User, client.Controller.UserGroups)
		} else if freeListening {
			adFreeExcluded = groupsAdFreeExcluded(client.Controller.anonymousScope(client.ListenLink))
		}
		if client.User != nil {
			for _, userGroup := range client.Controller.userGroups(client.User) {
				if userGroup != nil && userGroup.AutoEnableNewTalkgroups {
					autoEnableNewTalkgroups = true
				}
			}
			if client.User.UserGroupId > 0 {
				if userGroup := client.Controller.UserGroups.Get(client.User.UserGroupId); userGroup != nil && userGroup.BillingEnabled {
					pricingOptions = userGroup.GetVisiblePricingOptions()
				}
			}
		} else if freeListening {
			for _, g := range client.Controller.anonymousScope(client.ListenLink) {
				if g != nil && g.AutoEnableNewTalkgroups {
					autoEnableNewTalkgroups = true
				}
			}
		}
	}

	var payload = map[string]any{
		"alerts":      Alerts,
		"branding":    options.Branding,
		"email":       options.Email,
		"groups":      client.GroupsMap,
		"groupsData":  client.GroupsData,
		"keypadBeeps": GetKeypadBeeps(options),
		"options": map[string]any{
			"userRegistrationEnabled": options.UserRegistrationEnabled,
			"stripePaywallEnabled":    options.StripePaywallEnabled,
			"emailServiceEnabled":     options.EmailServiceEnabled,
			"stripePublishableKey":    options.StripePublishableKey,
			"pricingOptions":          pricingOptions,
			"baseUrl":                 options.BaseUrl,
			"uiAccentColor":           options.UIAccentColor,
			"transcriptionEnabled":    options.TranscriptionConfig.Enabled,
			"incidentMappingEnabled": options.MappingIntegration.IncidentMappingEnabled,
			"incidentGroupingEnabled": options.MappingIntegration.IncidentMappingEnabled &&
				options.MappingIntegration.IncidentGroupingEnabled,
			// socialPosting shows Post on incidents for admins and social.post roles.
			"socialPosting": client.Controller != nil && client.Controller.SocialPosting.CanPost(client.User),
			"newPinFlashSeconds": func() uint {
				// Empty tone sound means the UX fields were never saved — use product defaults.
				if strings.TrimSpace(options.MappingIntegration.NewPinToneSound) == "" &&
					options.MappingIntegration.NewPinFlashSeconds == 0 {
					return 5
				}
				return options.MappingIntegration.NewPinFlashSeconds
			}(),
			"newPinToneEnabled": func() bool {
				if strings.TrimSpace(options.MappingIntegration.NewPinToneSound) == "" &&
					options.MappingIntegration.NewPinFlashSeconds == 0 &&
					!options.MappingIntegration.NewPinToneEnabled {
					return true
				}
				return options.MappingIntegration.NewPinToneEnabled
			}(),
			"newPinToneSound": func() string {
				if s := strings.TrimSpace(options.MappingIntegration.NewPinToneSound); s != "" {
					return s
				}
				return "quiet"
			}(),
			"mapBasemapProvider": options.MappingIntegration.MapBasemapProvider,
			// Audio encryption: clients need the relay URL and client token to
			// perform their own ECDH key exchange. The raw AES key is never sent here.
			// The client token is auto-fetched from the relay using the server's API key.
			"audioEncryptionEnabled":    options.AudioEncryptionEnabled,
			"relayServerURL":            getRelayServerURL(),
			"audioClientToken":          client.Controller.AudioClientToken,
			"autoEnableNewTalkgroups":   autoEnableNewTalkgroups,
			"features":                  features,
			"freeListening":             freeListening,
			"upgradeAvailable":          upgradeAvailable,
			"adFreeExcluded":            adFreeExcluded,
		},
		"playbackGoesLive":   options.PlaybackGoesLive,
		"showListenersCount": options.ShowListenersCount,
		"systems":            client.SystemsMap,
		"tags":               client.TagsMap,
		"tagsData":           client.TagsData,
		"time12hFormat":      options.Time12hFormat,
		"timeZone":           options.TimeZone,
	}

	// Include user settings if user is authenticated
	if client.User != nil {
		payload["publicApiEnabled"] = client.User.PublicApiEnabled
		payload["delayModerator"] = client.Controller != nil && client.Controller.DelayModeration.IsModerator(client.User)
		if client.Controller != nil && !client.User.SystemAdmin {
			payload["adminPermissions"] = client.Controller.AdminRoles.Permissions(client.User.Id)
		}
		payload["publicApiCapabilities"] = client.User.PublicApiCaps()
		if client.User.Settings != "" {
			var userSettings map[string]interface{}
			if err := json.Unmarshal([]byte(client.User.Settings), &userSettings); err == nil {
				payload["userSettings"] = userSettings
			}
		}
	}

	// Non-blocking send to prevent deadlock; config is critical so retry briefly.
	client.sendMessage(&Message{Command: MessageCommandConfig, Payload: payload}, 3*time.Second)
}

// sendMessage enqueues a websocket message. Most traffic is best-effort; critical
// messages (config) wait up to maxWait rather than being dropped silently.
func (client *Client) sendMessage(msg *Message, maxWait time.Duration) {
	if client.Send == nil || msg == nil {
		return
	}
	select {
	case client.Send <- msg:
		return
	default:
	}
	if maxWait <= 0 {
		return
	}
	timer := time.NewTimer(maxWait)
	defer timer.Stop()
	select {
	case client.Send <- msg:
	case <-timer.C:
		if client.Controller != nil {
			client.Controller.Logs.LogEvent(LogLevelWarn,
				fmt.Sprintf("dropped websocket %s message to ip %s (send channel full)", msg.Command, client.GetRemoteAddr()))
		}
	}
}

func (client *Client) SendListenersCount(count int) {
	client.sendMessage(&Message{
		Command: MessagecommandListenersCount,
		Payload: count,
	}, 0)
}

type Clients struct {
	Map   map[*Client]bool
	mutex sync.Mutex
}

func NewClients() *Clients {
	return &Clients{
		Map:   map[*Client]bool{},
		mutex: sync.Mutex{},
	}
}

// IsDeviceLiveFeedActive returns true if any connected client with the given
// FCM token has an active live feed. Used to skip VoIP pushes for devices
// that are already receiving audio via WebSocket.
func (clients *Clients) IsDeviceLiveFeedActive(fcmToken string) bool {
	if fcmToken == "" {
		return false
	}
	clients.mutex.Lock()
	defer clients.mutex.Unlock()
	for c := range clients.Map {
		if c.FCMToken == fcmToken && c.Livefeed != nil && !c.Livefeed.IsAllOff() {
			return true
		}
	}
	return false
}

// ClearSessionsForPushToken clears the in-memory FCM / push link on any
// WebSocket client that was associated with this token (same string as stored
// in deviceTokens.fcmToken and sent to the relay). Call after removing the
// token from the database so live-feed and disconnect logic do not treat the
// session as still bound to a registered device.
func (clients *Clients) ClearSessionsForPushToken(pushToken string) {
	if clients == nil || pushToken == "" {
		return
	}
	clients.mutex.Lock()
	defer clients.mutex.Unlock()
	for c := range clients.Map {
		if c.FCMToken == pushToken {
			c.FCMToken = ""
		}
	}
}

// IsUserLiveFeedActive returns true if any connected client for the given
// user ID has an active live feed. Used to skip VoIP pushes when the user
// is already listening via WebSocket on any device.
func (clients *Clients) IsUserLiveFeedActive(userId uint64) bool {
	if userId == 0 {
		return false
	}
	clients.mutex.Lock()
	defer clients.mutex.Unlock()
	for c := range clients.Map {
		if c.User != nil && c.User.Id == userId && c.Livefeed != nil && !c.Livefeed.IsAllOff() {
			return true
		}
	}
	return false
}

func (clients *Clients) Add(client *Client) {
	clients.mutex.Lock()
	defer clients.mutex.Unlock()

	if client != nil && client.ConnectedAt.IsZero() {
		client.ConnectedAt = time.Now().UTC()
	}
	clients.Map[client] = true
}

func (clients *Clients) Count() int {
	return len(clients.Map)
}

// EmitIncidentUpdate notifies connected clients that incident mapping finished
// for a call (map pin / alert location icon refresh). Does not require livefeed.
func (clients *Clients) EmitIncidentUpdate(controller *Controller, call *Call, payload map[string]any) {
	clients.emitToMapClients(controller, call, MessageCommandIncident, payload)
}

// emitToMapClients sends one message to every client that may see call on the
// map: the map feature, the listener's delay, moderation and access rules.
func (clients *Clients) emitToMapClients(controller *Controller, call *Call, command string, payload any) {
	if controller == nil || call == nil || call.System == nil || call.Talkgroup == nil || payload == nil {
		return
	}
	clients.mutex.Lock()
	var targets []*Client
	restricted := controller.requiresUserAuth()
	if controller.DelayModeration.IsRemoved(call.Id) {
		clients.mutex.Unlock()
		return
	}
	for c := range clients.Map {
		if !controller.clientHasFeature(c, "map") {
			continue
		}
		if delay := controller.clientEffectiveDelay(c, call, controller.Delayer.getSystemDelay(call)); delay > 0 &&
			time.Now().Before(call.Timestamp.Add(time.Duration(delay)*time.Minute)) {
			continue
		}
		if restricted {
			if c.User != nil {
				if !controller.userHasAccess(c.User, call) {
					continue
				}
			} else if controller.anonymousAllowed(c.ListenLink) {
				if !controller.anonymousHasCallAccess(c.ListenLink, call) {
					continue
				}
			} else {
				continue
			}
		}
		targets = append(targets, c)
	}
	clients.mutex.Unlock()

	msg := &Message{Command: command, Payload: payload}
	for _, c := range targets {
		select {
		case c.Send <- msg:
		default:
		}
	}
}

func (clients *Clients) EmitCall(controller *Controller, call *Call) {
	clients.mutex.Lock()
	defer clients.mutex.Unlock()

	for c := range clients.Map {
		presented := controller.prepareCallEmit(call, c)
		if presented == nil {
			continue
		}

		if controller.Delayer.CanDelayForClient(presented, c) {
			controller.Delayer.DelayForClient(presented, c)
		} else {
			// Non-blocking send to prevent deadlock
			msg := &Message{Command: MessageCommandCall, Payload: presented}
			select {
			case c.Send <- msg:
				// Message sent successfully
			default:
				// Channel full, skip this client to avoid blocking
				// Client will catch up on next call or disconnect
			}
		}
	}

	// Buffer call for disconnected clients within reconnection grace period
	if controller.ReconnectionMgr != nil {
		controller.ReconnectionMgr.BufferCallForDisconnected(call)
	}
}

func (clients *Clients) EmitConfig(controller *Controller) {
	clients.mutex.Lock()
	defer clients.mutex.Unlock()

	count := len(clients.Map)
	restricted := controller.requiresUserAuth()
	showListenersCount := controller.Options.ShowListenersCount

	for c := range clients.Map {
		if restricted && c.User == nil && !controller.anonymousAllowed(c.ListenLink) {
			// Don't PIN-poke unauthenticated clients on every config broadcast
			// (incoming calls). They already get a PIN challenge from CFG.
			continue
		}
		c.SendConfig(controller.Groups, controller.Options, controller.Systems, controller.Tags)

		if showListenersCount {
			c.SendListenersCount(count)
		}
	}
}

func (clients *Clients) EmitListenersCount() {
	clients.mutex.Lock()
	defer clients.mutex.Unlock()

	count := len(clients.Map)

	for c := range clients.Map {
		c.SendListenersCount(count)
	}
}

// ListenerDeviceSnapshot is one live WebSocket session for the admin roster.
type ListenerDeviceSnapshot struct {
	IP             string    `json:"ip"`
	ClientKind     string    `json:"clientKind"` // "web" | "mobile"
	LivefeedActive bool      `json:"livefeedActive"`
	ConnectedAt    time.Time `json:"connectedAt"`
	PinExpired     bool      `json:"pinExpired"`
}

// ListenerUserSnapshot groups one user's live sessions (or anonymous sockets).
type ListenerUserSnapshot struct {
	UserId      uint64                   `json:"userId"`
	Email       string                   `json:"email"`
	FirstName   string                   `json:"firstName"`
	LastName    string                   `json:"lastName"`
	Anonymous   bool                     `json:"anonymous,omitempty"`
	DeviceCount int                      `json:"deviceCount"`
	Devices     []ListenerDeviceSnapshot `json:"devices"`
}

// ListenersSnapshot is the admin-facing live listeners roster.
type ListenersSnapshot struct {
	TotalConnections     int                    `json:"totalConnections"`
	UniqueUsers          int                    `json:"uniqueUsers"`
	AnonymousConnections int                    `json:"anonymousConnections"`
	Listeners            []ListenerUserSnapshot `json:"listeners"`
}

// SnapshotListeners builds a grouped roster of live WebSocket clients.
// PIN and FCM tokens are never included.
func (clients *Clients) SnapshotListeners() ListenersSnapshot {
	clients.mutex.Lock()
	defer clients.mutex.Unlock()

	type group struct {
		user    *User
		anon    bool
		devices []ListenerDeviceSnapshot
	}

	byUser := map[uint64]*group{}
	var anonGroup *group
	total := 0
	anonCount := 0

	for c := range clients.Map {
		if c == nil {
			continue
		}
		total++

		ip := ""
		if c.request != nil {
			ip = GetRemoteAddr(c.request)
		}
		kind := "web"
		if c.FCMToken != "" {
			kind = "mobile"
		}
		live := c.Livefeed != nil && !c.Livefeed.IsAllOff()
		connectedAt := c.ConnectedAt
		if connectedAt.IsZero() {
			connectedAt = time.Now().UTC()
		}
		dev := ListenerDeviceSnapshot{
			IP:             ip,
			ClientKind:     kind,
			LivefeedActive: live,
			ConnectedAt:    connectedAt.UTC(),
			PinExpired:     c.PinExpired,
		}

		if c.User != nil && c.User.Id > 0 {
			g := byUser[c.User.Id]
			if g == nil {
				g = &group{user: c.User}
				byUser[c.User.Id] = g
			}
			g.devices = append(g.devices, dev)
			continue
		}

		anonCount++
		if anonGroup == nil {
			anonGroup = &group{anon: true}
		}
		anonGroup.devices = append(anonGroup.devices, dev)
	}

	sortDevices := func(devs []ListenerDeviceSnapshot) {
		sort.Slice(devs, func(i, j int) bool {
			return devs[i].ConnectedAt.After(devs[j].ConnectedAt)
		})
	}

	listeners := make([]ListenerUserSnapshot, 0, len(byUser)+1)
	for _, g := range byUser {
		sortDevices(g.devices)
		u := g.user
		listeners = append(listeners, ListenerUserSnapshot{
			UserId:      u.Id,
			Email:       u.Email,
			FirstName:   u.FirstName,
			LastName:    u.LastName,
			DeviceCount: len(g.devices),
			Devices:     g.devices,
		})
	}

	sort.Slice(listeners, func(i, j int) bool {
		ai := strings.ToLower(strings.TrimSpace(listeners[i].LastName + " " + listeners[i].FirstName + " " + listeners[i].Email))
		aj := strings.ToLower(strings.TrimSpace(listeners[j].LastName + " " + listeners[j].FirstName + " " + listeners[j].Email))
		if ai == aj {
			return listeners[i].UserId < listeners[j].UserId
		}
		return ai < aj
	})

	if anonGroup != nil && len(anonGroup.devices) > 0 {
		sortDevices(anonGroup.devices)
		listeners = append(listeners, ListenerUserSnapshot{
			Anonymous:   true,
			DeviceCount: len(anonGroup.devices),
			Devices:     anonGroup.devices,
		})
	}

	return ListenersSnapshot{
		TotalConnections:     total,
		UniqueUsers:          len(byUser),
		AnonymousConnections: anonCount,
		Listeners:            listeners,
	}
}

func (clients *Clients) Remove(client *Client) {
	clients.mutex.Lock()
	defer clients.mutex.Unlock()

	delete(clients.Map, client)
}

func (clients *Clients) UserConnectionCount(user *User) uint {
	if user == nil {
		return 0
	}

	clients.mutex.Lock()
	defer clients.mutex.Unlock()

	var count uint
	var toRemove []*Client

	for c := range clients.Map {
		if c.User == user {
			// Check if connection is still alive
			// If Send channel is nil, the client has disconnected
			if c.Send == nil {
				toRemove = append(toRemove, c)
				continue
			}

			// Check if websocket connection is still open
			if c.Conn == nil {
				toRemove = append(toRemove, c)
				continue
			}

			// Connection appears to be alive
			count++
		}
	}

	// Remove dead connections immediately
	for _, c := range toRemove {
		delete(clients.Map, c)
		// Try to trigger unregister for proper cleanup, but don't block
		if c.Controller != nil {
			select {
			case c.Controller.Unregister <- c:
			default:
			}
		}
	}

	return count
}

// EvictOldestUserConnections removes the user's oldest connections until at
// most keep remain, and returns them for the caller to close. Dead sockets stay
// registered until pongWait (90s) expires, so rejecting a new connection at the limit
// would lock out users whose app just reconnected.
func (clients *Clients) EvictOldestUserConnections(user *User, keep uint) []*Client {
	if user == nil {
		return nil
	}

	clients.mutex.Lock()
	defer clients.mutex.Unlock()

	var mine []*Client
	for c := range clients.Map {
		if c.User != nil && c.User.Id == user.Id {
			mine = append(mine, c)
		}
	}
	if uint(len(mine)) <= keep {
		return nil
	}

	sort.Slice(mine, func(i, j int) bool { return mine[i].ConnectedAt.Before(mine[j].ConnectedAt) })
	evicted := mine[:uint(len(mine))-keep]
	for _, c := range evicted {
		delete(clients.Map, c)
	}
	return evicted
}

// RefreshConfigForGroup refreshes configuration for all active clients belonging to users in the specified group
func (clients *Clients) RefreshConfigForGroup(controller *Controller, groupId uint64) {
	clients.mutex.Lock()
	defer clients.mutex.Unlock()

	restricted := controller.requiresUserAuth()
	showListenersCount := controller.Options.ShowListenersCount
	count := len(clients.Map)

	for c := range clients.Map {
		if c.User != nil && c.User.IsMemberOf(groupId) {
			if restricted {
				if c.User == nil {
					// Non-blocking send to prevent deadlock
					select {
					case c.Send <- &Message{Command: MessageCommandPin}:
					default:
						// Skip if channel full
					}
				} else {
					c.SendConfig(controller.Groups, controller.Options, controller.Systems, controller.Tags)
				}
			} else {
				c.SendConfig(controller.Groups, controller.Options, controller.Systems, controller.Tags)
			}

			if showListenersCount {
				c.SendListenersCount(count)
			}
		}
	}
}
