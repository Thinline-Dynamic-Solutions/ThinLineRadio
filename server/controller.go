// Copyright (C) 2019-2024 Chrystian Huot <chrystian@huot.qc.ca>
// Modified by Thinline Dynamic Solutions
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
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Controller struct {
	Admin                            *Admin
	Api                              *Api
	Apikeys                          *Apikeys
	Calls                            *Calls
	AudioStore                       *AudioStore
	AudioMigration                   *AudioMigration
	Clients                          *Clients
	Config                           *Config
	Database                         *Database
	Delayer                          *Delayer
	DelayModeration                  *DelayModeration
	AdminRoles                       *AdminRoles
	Dirwatches                       *Dirwatches
	Downstreams                      *Downstreams
	FFMpeg                           *FFMpeg
	Groups                           *Groups
	Logs                             *Logs
	Options                          *Options
	ReconnectionMgr                  *ReconnectionManager
	Scheduler                        *Scheduler
	Systems                          *Systems
	Tags                             *Tags
	Users                            *Users
	UserGroups                       *UserGroups
	ListenLinks                      *ListenLinks
	RegistrationCodes                *RegistrationCodes
	TransferRequests                 *TransferRequests
	DeviceTokens                     *DeviceTokens
	EmailService                     *EmailService
	ToneDetector                     *ToneDetector
	TranscriptionQueue               *TranscriptionQueue
	transcriptionQueueMu             sync.Mutex
	HydraTranscriptionRetrievalQueue *HydraTranscriptionRetrievalQueue
	KeywordMatcher                   *KeywordMatcher
	AlertEngine                      *AlertEngine
	IncidentMappingQueue             *IncidentMappingQueue
	IncidentGroups                   *IncidentGroupEngine
	SocialPosting                    *SocialPosting
	HallucinationDetector            *HallucinationDetector
	CentralManagement                *CentralManagementService
	Health                           *HealthService
	PublicApi                        *PublicApiService
	// Performance caches
	PreferencesCache  *PreferencesCache
	KeywordListsCache *KeywordListsCache
	CallNaturesCache  *CallNaturesCache
	IdLookupsCache    *IdLookupsCache
	RecentAlertsCache *RecentAlertsCache
	DedupCache        *DedupCache
	PagerAlertDedup   *PagerAlertDedup
	Register          chan *Client
	Unregister        chan *Client
	Ingest            chan *Call
	running           bool
	startupReady      atomic.Bool
	startupReadyAt    atomic.Int64       // unix nanos when config finished loading
	workerCancel      context.CancelFunc // Function to cancel worker context
	workersWg         sync.WaitGroup     // WaitGroup to track worker goroutines
	workerStats       struct {
		sync.Mutex
		activeWorkers  int
		totalCalls     int64
		avgProcessTime time.Duration
	}
	// RecentCalls is a per-second ring buffer used to publish a "calls/min"
	// stat on the central management heartbeat. Independent of workerStats so
	// it can be read without contending the worker hot path's lock.
	RecentCalls *RecentCallsRing
	// Pending tone sequences per talkgroup (for associating tones with subsequent voice calls)
	// Tones detected on tone-only calls are stored here and attached to the first subsequent voice call
	pendingTones      map[string]*PendingToneSequence // Key: "systemId:talkgroupId"
	pendingTonesMutex sync.Mutex

	// Waiting short calls per talkgroup (for waiting 15 seconds to see if a longer voice call arrives)
	// Short transcripts that don't meet minimum requirements are stored here with a timer
	// If a longer call arrives within 15 seconds, attach to that. Otherwise, attach to the short call.
	waitingShortCalls      map[string]*WaitingShortCall // Key: "systemId:talkgroupId"
	waitingShortCallsMutex sync.Mutex

	// Per-user mutexes to serialize authentication and prevent race conditions
	authMutexes      map[uint64]*sync.Mutex // Key: user ID
	authMutexesMutex sync.Mutex

	// Stop channel for the system health monitoring ticker (StartSystemHealthMonitoring)
	healthMonitorStop chan struct{}

	// Stop channels for per-system no-audio monitoring goroutines
	noAudioMonitorStops   map[uint64]chan struct{}
	noAudioMonitorStopsMu sync.Mutex

	// Stop channels and monitor start times for per-API-key no-audio monitoring
	apikeyNoAudioMonitorStops   map[uint64]chan struct{}
	apikeyNoAudioMonitorStarted map[uint64]int64
	apikeyNoAudioMonitorStopsMu sync.Mutex

	sdrtrunkHealth     map[uint64]*SdrtrunkHealthRecord
	sdrtrunkHealthMu   sync.Mutex
	sdrtrunkHealthStop chan struct{}
	sdrtrunkHealthFrom time.Time // when the health monitor started; sites get time to reconnect
	sdrtrunkSessions   *sdrtrunkHub
	sdrtrunkHubOnce    sync.Once
	coreCoord          *coreCoordinator
	coreOnce           sync.Once

	// Rate limiting
	RateLimiter         *RateLimiter
	LoginAttemptTracker *LoginAttemptTracker
	// TileRateLimiter is a separate, much higher-ceiling limiter for the map
	// tile proxy. A single page load/pan/zoom or a radar animation cycle can
	// legitimately fire hundreds of tile requests in a few seconds — far more
	// than any other endpoint — and the tile handler already protects the
	// upstream providers with on-disk caching + singleflight de-duplication,
	// so it doesn't need (and shouldn't share) the general anti-abuse budget.
	TileRateLimiter *RateLimiter

	// Auto-updater
	Updater *Updater

	// Debug logging for tones/keywords
	DebugLogger              *DebugLogger
	TranscriptionDebugLogger *TranscriptionDebugLogger

	// AudioKey holds the 32-byte AES-256-GCM master key fetched from the relay
	// server on startup. Stored in memory only — never persisted to the DB.
	// When nil/empty, audio is sent unencrypted (encryption disabled or relay unreachable).
	AudioKey []byte

	// AudioClientToken is fetched automatically from the relay server using the
	// server's registered API key. It is sent to clients in the config message so
	// they can perform their own ECDH key exchange with the relay server.
	// Stored in memory only — never persisted to the DB.
	AudioClientToken string

	// Relay suspension (full) — mirrored from relay /api/keys/details poll and relay webhook.
	RelaySuspensionMu   sync.RWMutex
	RelayFullySuspended bool
	RelaySuspendMessage string

	// Relay account sign-in (see relay_account.go). Username + refresh token
	// are persisted (Options); the short-lived access token and everything
	// below is in-memory only — reacquired from the refresh token on restart.
	RelayAccountMu              sync.RWMutex
	RelayAccountAccessToken     string
	RelayAccountAccessExpiresAt time.Time
	RelayAccountLastError       string
	relayRefreshRejectedAt      time.Time

	// Nominatim geocoding add-on subscription state, mirrored from the
	// relay's /api/geocode/status poll (see relay_account.go pollNominatimStatusOnce).
	NominatimMu                 sync.RWMutex
	NominatimSubscriptionStatus string
	NominatimCurrentPeriodEnd   time.Time
	// NominatimGatewayURL is the nominatim-gateway's public URL (e.g.
	// https://geocode.thinlineradio.com), also learned from that same poll —
	// this TLR server calls it DIRECTLY for geocoding, no relay proxying.
	NominatimGatewayURL string
}

// WaitingShortCall represents a short voice call that is waiting for a longer one to arrive
type WaitingShortCall struct {
	Call         *Call
	PendingTones *PendingToneSequence
	Timer        *time.Timer
	CancelChan   chan bool
}

const (
	// pendingToneTimeoutMinutes is how long to keep pending tones before expiring
	// If tones don't get attached to a voice call within this time, they're considered orphaned
	// Set to 2 minutes to prevent unrelated incidents from merging together
	pendingToneTimeoutMinutes = 2
	// orphanedToneAlertSeconds is how long to wait after the last stacked tone clip before
	// creating DB alerts when no voice dispatch arrives on this talkgroup.
	orphanedToneAlertSeconds = 60
	// orphanedToneCoreGraceSeconds is how much longer the orphan alert waits while SDRTrunk
	// Core is still collecting a call on the talkgroup that started after the tones. It
	// keeps the total under pendingToneTimeoutMinutes so the voice can still attach.
	orphanedToneCoreGraceSeconds = 45
	// shortCallWaitSeconds is how long to wait for a longer voice call before attaching to a short one
	shortCallWaitSeconds = 15
)

func NewController(config *Config) *Controller {
	controller := &Controller{
		Clients:           NewClients(),
		Config:            config,
		Apikeys:           NewApikeys(),
		Dirwatches:        NewDirwatches(),
		FFMpeg:            NewFFMpeg(),
		Groups:            NewGroups(),
		Logs:              NewLogs(),
		Options:           NewOptions(),
		Systems:           NewSystems(),
		Tags:              NewTags(),
		Register:          make(chan *Client, 8192),
		Unregister:        make(chan *Client, 8192),
		Ingest:            make(chan *Call, 8192),
		pendingTones:      make(map[string]*PendingToneSequence),
		waitingShortCalls: make(map[string]*WaitingShortCall),
		authMutexes:       make(map[uint64]*sync.Mutex),
		RecentCalls:       NewRecentCallsRing(),
	}

	controller.Admin = NewAdmin(controller)
	controller.Api = NewApi(controller)
	controller.Calls = NewCalls(controller)
	controller.AudioStore = NewAudioStore(controller)
	controller.AudioMigration = NewAudioMigration(controller)
	controller.Database = NewDatabase(config)
	controller.Users = NewUsers()
	controller.UserGroups = NewUserGroups()
	controller.ListenLinks = NewListenLinks()
	controller.RegistrationCodes = NewRegistrationCodes()
	controller.TransferRequests = NewTransferRequests()
	controller.DeviceTokens = NewDeviceTokens()
	controller.EmailService = NewEmailService(controller)
	controller.CentralManagement = NewCentralManagementService(controller)
	controller.Health = NewHealthService(controller)
	controller.PublicApi = NewPublicApiService(controller)
	controller.Delayer = NewDelayer(controller)
	controller.DelayModeration = NewDelayModeration(controller)
	controller.AdminRoles = NewAdminRoles(controller)
	controller.Downstreams = NewDownstreams(controller)
	controller.Scheduler = NewScheduler(controller)

	// Initialize performance caches
	controller.PreferencesCache = NewPreferencesCache(controller)
	controller.KeywordListsCache = NewKeywordListsCache(controller)
	controller.CallNaturesCache = NewCallNaturesCache(controller)
	controller.IdLookupsCache = NewIdLookupsCache(controller)
	controller.RecentAlertsCache = NewRecentAlertsCache(controller)
	controller.DedupCache = NewDedupCache(defaults.options.duplicateDetectionTimeFrame, defaults.options.duplicateTimestampWindow)
	controller.PagerAlertDedup = NewPagerAlertDedup()

	controller.Logs.setDaemon(config.daemon)
	controller.Logs.setDatabase(controller.Database)
	controller.Logs.InstallLogCapture()

	// Initialize debug logger for tones/keywords if enabled in config
	if config.EnableDebugLog {
		debugLogger, err := NewDebugLogger("tone-keyword-debug.log")
		if err != nil {
			log.Printf("Warning: Failed to create debug logger: %v", err)
		} else {
			controller.DebugLogger = debugLogger
			log.Println("Tone & Keyword debug logging enabled - writing to tone-keyword-debug.log")
		}

		// Also initialize transcription debug logger
		transcriptionDebugLogger, err := NewTranscriptionDebugLogger("transcription-tone-debug.log")
		if err != nil {
			log.Printf("Warning: Failed to create transcription debug logger: %v", err)
		} else {
			controller.TranscriptionDebugLogger = transcriptionDebugLogger
			log.Println("Transcription tone removal debug logging enabled - writing to transcription-tone-debug.log")
		}
	}

	// Initialize tone detection and transcription components
	controller.ToneDetector = NewToneDetector()
	controller.KeywordMatcher = NewKeywordMatcher()
	controller.AlertEngine = NewAlertEngine(controller)
	controller.IncidentMappingQueue = NewIncidentMappingQueue(controller)
	controller.IncidentGroups = NewIncidentGroupEngine(controller)
	controller.SocialPosting = NewSocialPosting(controller)
	controller.HallucinationDetector = NewHallucinationDetector(controller)

	// Initialize rate limiting
	// General rate limiter: 1000 requests per minute per IP
	controller.RateLimiter = NewRateLimiter(1000, 1*time.Minute)
	// Tile rate limiter: much higher ceiling — map tiles are bulky by nature
	// (a single viewport render or radar animation cycle needs hundreds of
	// them) and are already disk-cached + singleflight-deduped, so they get
	// their own budget instead of competing with API calls for the general one.
	controller.TileRateLimiter = NewRateLimiter(12000, 1*time.Minute)
	// Login attempt tracker: 6 failed attempts = 15 minute block
	controller.LoginAttemptTracker = NewLoginAttemptTracker(6, 15*time.Minute)

	// Initialize auto-updater (always created so admin API works;
	// background checks only run when auto_update = true in the ini).
	controller.Updater = NewUpdater(controller)

	// Initialize reconnection manager with default settings
	// Will be reconfigured with actual settings from Options after Options.Read()
	controller.ReconnectionMgr = NewReconnectionManager(controller, 60*time.Second, 100, true)

	// Initialize transcription queue (if transcription is enabled in options)
	// This will be initialized after Options.Read() in Start()

	onDeferredTalkgroupRemovals = controller.startTalkgroupPurge

	return controller
}

func (controller *Controller) EmitCall(call *Call) {
	// Forwarded calls (received from another TLR server via downstream) are never
	// re-forwarded — only emitted to local clients — to prevent circular loops.
	if call.IsForwarded {
		go controller.Clients.EmitCall(controller, call)
		return
	}

	// If call is already marked as delayed (system-wide delay),
	// it's already been processed - just emit it
	if call.Delayed {
		go controller.Downstreams.Send(controller, call)
		go controller.Clients.EmitCall(controller, call)
		return
	}

	// Downstreams are not delayed, except where a moderator may still remove the call.
	if controller.DelayModeration.IsModerated(call) {
		controller.sendDownstreamAfterModeration(call)
	} else {
		go controller.Downstreams.Send(controller, call)
	}

	// Send to clients - Clients.EmitCall will handle per-client delays
	go controller.Clients.EmitCall(controller, call)
}

// prepareCallEmit applies patch present-as-one-TG and universal cross-talkgroup
// emit dedupe for this client. Returns nil when the client should not hear it.
func (controller *Controller) prepareCallEmit(call *Call, client *Client) *Call {
	if controller == nil || call == nil || client == nil {
		return nil
	}
	presented := controller.presentCallForClient(call, client.Livefeed, client.User, linkOf(client))
	if presented == nil {
		return nil
	}
	if client.EmitDedupe.ShouldSkip(presented) {
		return nil
	}
	return presented
}

// EmitCallToClient sends a call to a specific client with their individual delay settings
func (controller *Controller) EmitCallToClient(call *Call, client *Client) {
	if client == nil {
		return
	}
	presented := controller.prepareCallEmit(call, client)
	if presented == nil {
		return
	}

	// Prevent infinite recursion - don't check delay for already delayed calls
	if call.Delayed || presented.Delayed {
		msg := &Message{Command: MessageCommandCall, Payload: presented}
		select {
		case client.Send <- msg:
		default:
		}
		return
	}

	if controller.Delayer.CanDelayForClient(presented, client) {
		controller.Delayer.DelayForClient(presented, client)
	} else {
		msg := &Message{Command: MessageCommandCall, Payload: presented}
		select {
		case client.Send <- msg:
		default:
		}
	}
}

func (controller *Controller) EmitConfig() {
	go controller.Clients.EmitConfig(controller)
	go controller.Admin.BroadcastConfig()
}

// resolveGroupIdForLabel returns the database groupId for a label, refreshing from the DB
// when the in-memory id is stale (e.g. after duplicate-label cleanup or config import).
func (controller *Controller) resolveGroupIdForLabel(groupLabel string) (uint64, error) {
	groupLabel = strings.TrimSpace(groupLabel)
	if groupLabel == "" {
		groupLabel = "Unknown"
	}

	if group, ok := controller.Groups.GetGroupByLabel(groupLabel); ok && group.Id > 0 {
		var dbLabel string
		query := fmt.Sprintf(`SELECT "label" FROM "groups" WHERE "groupId" = %d`, group.Id)
		if err := controller.Database.Sql.QueryRow(query).Scan(&dbLabel); err == nil && dbLabel == group.Label {
			return group.Id, nil
		}
	}

	if err := controller.Groups.Read(controller.Database); err != nil {
		return 0, err
	}
	if group, ok := controller.Groups.GetGroupByLabel(groupLabel); ok && group.Id > 0 {
		return group.Id, nil
	}

	group := &Group{Label: groupLabel}
	controller.Groups.List = append(controller.Groups.List, group)
	if err := controller.Groups.Write(controller.Database); err != nil {
		return 0, err
	}
	if err := controller.Groups.Read(controller.Database); err != nil {
		return 0, err
	}
	if group, ok := controller.Groups.GetGroupByLabel(groupLabel); ok {
		controller.SyncConfigToFile()
		return group.Id, nil
	}
	return 0, fmt.Errorf("unable to resolve group %s", groupLabel)
}

// resolveTagIdForLabel returns the database tagId for a label, refreshing from the DB
// when the in-memory id is stale.
func (controller *Controller) resolveTagIdForLabel(tagLabel string) (uint64, error) {
	tagLabel = strings.TrimSpace(tagLabel)
	if tagLabel == "" {
		tagLabel = "Untagged"
	}

	if tag, ok := controller.Tags.GetTagByLabel(tagLabel); ok && tag.Id > 0 {
		var dbLabel string
		query := fmt.Sprintf(`SELECT "label" FROM "tags" WHERE "tagId" = %d`, tag.Id)
		if err := controller.Database.Sql.QueryRow(query).Scan(&dbLabel); err == nil && dbLabel == tag.Label {
			return tag.Id, nil
		}
	}

	if err := controller.Tags.Read(controller.Database); err != nil {
		return 0, err
	}
	if tag, ok := controller.Tags.GetTagByLabel(tagLabel); ok && tag.Id > 0 {
		return tag.Id, nil
	}

	tag := &Tag{Label: tagLabel}
	controller.Tags.List = append(controller.Tags.List, tag)
	if err := controller.Tags.Write(controller.Database); err != nil {
		return 0, err
	}
	if err := controller.Tags.Read(controller.Database); err != nil {
		return 0, err
	}
	if tag, ok := controller.Tags.GetTagByLabel(tagLabel); ok {
		controller.SyncConfigToFile()
		return tag.Id, nil
	}
	return 0, fmt.Errorf("unable to resolve tag %s", tagLabel)
}

func (controller *Controller) IngestCall(call *Call) {
	if call != nil && call.CoreRecordingId != "" {
		defer func() {
			if call.CoreAccepted {
				controller.core().stored(call)
			} else {
				controller.core().rejected(call)
			}
		}()
	}

	var (
		err         error
		groupId     uint64
		groupLabel  string
		ok          bool
		populated   bool
		system      *System
		systemId    uint
		tagId       uint64
		tagLabel    string
		talkgroup   *Talkgroup
		talkgroupId uint
	)

	logCall := func(call *Call, level string, message string) {
		call.CoreRejectReason = message
		var systemRef interface{} = "nil"
		var talkgroupIdForLog uint = 0
		if system != nil {
			systemRef = system.SystemRef
		}

		// Use the talkgroup REF (the radio system's TGID) - NOT the database ID
		if call.Talkgroup != nil {
			talkgroupIdForLog = call.Talkgroup.TalkgroupRef
		} else if talkgroup != nil {
			talkgroupIdForLog = talkgroup.TalkgroupRef
		}

		// Log basic info (keep existing format for compatibility)
		controller.Logs.LogEvent(level, fmt.Sprintf("newcall: system=%v talkgroup=%v file=%v %v", systemRef, talkgroupIdForLog, call.AudioFilename, message))
	}

	logError := func(err error) {
		call.CoreRejectReason = err.Error()
		controller.Logs.LogEvent(LogLevelError, fmt.Sprintf("controller.ingestcall: %v", err.Error()))
	}

	// Get system ID from call (v6 style - simple uint)
	if call.SystemId > 0 {
		systemId = call.SystemId
	} else if call.Meta.SystemRef > 0 {
		systemId = call.Meta.SystemRef
	} else if call.System != nil {
		systemId = uint(call.System.SystemRef)
	}

	// Get talkgroup ID from call (v6 style - simple uint)
	if call.TalkgroupId > 0 {
		talkgroupId = call.TalkgroupId
	} else if call.Meta.TalkgroupRef > 0 {
		talkgroupId = call.Meta.TalkgroupRef
	} else if call.Talkgroup != nil {
		talkgroupId = call.Talkgroup.TalkgroupRef
	}

	// Lookup system (v6 style - by ID/Ref)
	if systemId > 0 {
		// Try by Ref first (v6 used Id which maps to Ref in v7)
		if system, ok = controller.Systems.GetSystemByRef(systemId); !ok {
			// Fallback to by Id
			system, _ = controller.Systems.GetSystemById(uint64(systemId))
		}
	}

	// An upload to a main system goes to the subsystem that owns the talkgroup under
	// that main system. Talkgroups no subsystem owns stay on the main system, which
	// only stores them when its own auto-populate is on.
	if system != nil && system.IsMain {
		if sub, routed := controller.Systems.RouteFromMain(system, talkgroupId, call.Patches); routed {
			system = sub
			systemId = sub.SystemRef
			call.SystemId = sub.SystemRef
			call.Meta.SystemRef = sub.SystemRef
		}
	}

	if system != nil {
		if system.Blacklists.IsBlacklisted(talkgroupId) {
			logCall(call, LogLevelInfo, "blacklisted")
			return
		}
		if talkgroupId > 0 {
			talkgroup, _ = system.Talkgroups.GetTalkgroupByRef(talkgroupId)
		}

		// P25 Patch Handling (Early Check): If the main talkgroup doesn't exist but we have patches,
		// check if any patched talkgroup exists. This helps with auto-populate and blacklist checks.
		if talkgroup == nil && len(call.Patches) > 0 {
			for _, patchedTgId := range call.Patches {
				if patchedTgId == 0 {
					continue
				}

				// Check blacklist for patched talkgroups too
				if system.Blacklists.IsBlacklisted(patchedTgId) {
					logCall(call, LogLevelInfo, "blacklisted (patched talkgroup)")
					return
				}

				if patchedTalkgroup, ok := system.Talkgroups.GetTalkgroupByRef(patchedTgId); ok {
					// Found a valid patched talkgroup - use it
					originalTalkgroupId := talkgroupId
					talkgroup = patchedTalkgroup
					talkgroupId = patchedTgId

					// Add original patch TGID to patches if not already there
					if originalTalkgroupId > 0 && originalTalkgroupId != patchedTgId {
						alreadyInPatches := false
						for _, existingPatch := range call.Patches {
							if existingPatch == originalTalkgroupId {
								alreadyInPatches = true
								break
							}
						}
						if !alreadyInPatches {
							call.Patches = append(call.Patches, originalTalkgroupId)
						}
					}

					// Update call references
					call.TalkgroupId = talkgroupId
					call.Meta.TalkgroupRef = talkgroupId

					break // Use first valid patched talkgroup
				}
			}
		}
	}

	if system != nil && talkgroup != nil && talkgroup.Hidden {
		logCall(call, LogLevelInfo, "hidden channel")
		return
	}

	if controller.Options.AutoPopulate && system == nil && systemId > 0 {
		populated = true

		system = NewSystem()
		// V6 style: directly assign the ID
		system.Id = uint64(systemId)
		system.SystemRef = systemId
		system.AutoPopulate = true
		system.AlertsEnabled = true
		system.AutoPopulateAlertsEnabled = true

		if len(call.Meta.SystemLabel) > 0 {
			system.Label = call.Meta.SystemLabel
		} else {
			system.Label = fmt.Sprintf("System %v", systemId)
		}

		maxOrder := uint(0)
		for _, existing := range controller.Systems.List {
			if existing != nil && existing.Order > maxOrder {
				maxOrder = existing.Order
			}
		}
		system.Order = maxOrder + 1

		controller.Systems.List = append(controller.Systems.List, system)
	}

	// Per-system AutoPopulate is authoritative for talkgroups. Global AutoPopulate
	// only creates unknown systems (above); it must not keep adding TGs after the
	// system switch is turned off.
	if system != nil && system.AutoPopulate {
		if talkgroup == nil && talkgroupId > 0 {
			populated = true

			groupLabels := []string{"Unknown"}
			if len(call.Meta.TalkgroupGroups) > 0 {
				groupLabels = call.Meta.TalkgroupGroups
			}
			groupLabel = groupLabels[0]

			tagLabel = "Untagged"
			if len(call.Meta.TalkgroupTag) > 0 {
				tagLabel = call.Meta.TalkgroupTag
			}

			if resolvedGroupId, resolveErr := controller.resolveGroupIdForLabel(groupLabel); resolveErr != nil {
				logError(resolveErr)
				return
			} else {
				groupId = resolvedGroupId
			}

			if resolvedTagId, resolveErr := controller.resolveTagIdForLabel(tagLabel); resolveErr != nil {
				logError(resolveErr)
				return
			} else {
				tagId = resolvedTagId
			}

			// Find the max Order value among existing talkgroups to assign new talkgroup at the end
			maxOrder := uint(0)
			for _, existingTg := range system.Talkgroups.List {
				if existingTg.Order > maxOrder {
					maxOrder = existingTg.Order
				}
			}

			talkgroup = &Talkgroup{
				GroupIds:       []uint64{groupId},
				Label:          fmt.Sprintf("%d", talkgroupId),
				Name:           fmt.Sprintf("%d", talkgroupId),
				TalkgroupRef:   talkgroupId,
				TagId:          tagId,
				Order:          maxOrder + 1, // Assign order at the end of the list
				AlertsEnabled:  system.AutoPopulateAlertsEnabled,
				AlertEveryCall: true,
			}

			// Update label and name if provided (v6 style)
			if len(call.Meta.TalkgroupLabel) > 0 && talkgroup.Label != call.Meta.TalkgroupLabel {
				populated = true
				talkgroup.Label = call.Meta.TalkgroupLabel
			}

			// Set Name: use TalkgroupName if available, otherwise fallback to Label
			// This fixes SDR Trunk uploads that only send label/tgid but no name
			if len(call.Meta.TalkgroupName) > 0 {
				populated = true
				talkgroup.Name = call.Meta.TalkgroupName
			} else {
				// When TalkgroupName is not available, use Label as fallback
				// instead of leaving it as the talkgroup ID number
				populated = true
				talkgroup.Name = talkgroup.Label
			}

			system.Talkgroups.List = append(system.Talkgroups.List, talkgroup)
		}
	}

	// Populate call.Units from Meta.UnitRefs when empty (for processing / emit before WriteCall).
	if len(call.Units) == 0 && len(call.Meta.UnitRefs) > 0 {
		for _, unitRef := range call.Meta.UnitRefs {
			call.Units = append(call.Units, CallUnit{
				UnitRef: unitRef,
				Offset:  0,
			})
		}
	}

	// Merge heard units into system config when per-system autoPopulateUnits is enabled
	// (independent of talkgroup/system auto-populate).
	if system != nil && system.AutoPopulateUnits {
		units := NewUnits()
		if len(call.Meta.UnitRefs) > 0 {
			for i, unitRef := range call.Meta.UnitRefs {
				if len(call.Meta.UnitLabels)-1 >= i {
					if len(call.Meta.UnitLabels[i]) > 0 {
						units.Add(unitRef, call.Meta.UnitLabels[i])
					}
				}
			}
		}
		if ok := system.Units.Merge(units); ok {
			populated = true
		}
	}

	// Unit alias auto-learn: record radio unitRef observations (transcript filled in later).
	if unitLearnEnabled(call) && callHasUnitRefs(call) {
		go controller.processUnitAutoLearn(call, "")
	}

	if populated {
		if err = controller.Systems.Write(controller.Database); err != nil {
			logError(err)
			// The write transaction was rolled back, but any INSERT…RETURNING that
			// executed before the failure may have left phantom talkgroup IDs in the
			// in-memory structs (e.g. talkgroup.Id set to a sequence value that was
			// never committed).  Re-read from the DB to restore a consistent state so
			// that subsequent WriteCall attempts don't reference non-existent IDs.
			if readErr := controller.Systems.Read(controller.Database); readErr != nil {
				logError(readErr)
			}
			return
		}

		if err = controller.Systems.Read(controller.Database); err != nil {
			logError(err)
			return
		}

		// Sync config to file if enabled
		controller.SyncConfigToFile()

		// Re-lookup system and talkgroup after read (v6 style - simple lookup)
		if systemId > 0 {
			if system, ok = controller.Systems.GetSystemByRef(systemId); !ok {
				if system, ok = controller.Systems.GetSystemById(uint64(systemId)); !ok {
					system = nil
				}
			}
		}

		if system != nil && talkgroupId > 0 {
			talkgroup, _ = system.Talkgroups.GetTalkgroupByRef(talkgroupId)
		}

		// P25 Patch Handling (After Re-lookup): Check patches again after auto-populate
		if system != nil && talkgroup == nil && len(call.Patches) > 0 {
			originalTalkgroupId := talkgroupId
			for _, patchedTgId := range call.Patches {
				if patchedTgId == 0 {
					continue
				}
				if patchedTalkgroup, ok := system.Talkgroups.GetTalkgroupByRef(patchedTgId); ok {
					talkgroup = patchedTalkgroup
					talkgroupId = patchedTgId

					if originalTalkgroupId > 0 && originalTalkgroupId != patchedTgId {
						alreadyInPatches := false
						for _, existingPatch := range call.Patches {
							if existingPatch == originalTalkgroupId {
								alreadyInPatches = true
								break
							}
						}
						if !alreadyInPatches {
							call.Patches = append(call.Patches, originalTalkgroupId)
						}
					}

					call.TalkgroupId = talkgroupId
					call.Meta.TalkgroupRef = talkgroupId

					break
				}
			}
		}

		// Emit config asynchronously to avoid blocking worker
		go controller.EmitConfig()
	}

	// Set call.System and call.Talkgroup for compatibility
	call.System = system
	call.Talkgroup = talkgroup

	// P25 Patch Handling: If the main talkgroup doesn't exist but we have patches,
	// check if any patched talkgroup exists and use it as the primary talkgroup.
	// This handles Harris P25 Phase II simulcast patches (64501-64599) where the
	// patch TGID is temporary but the patched talkgroups are the actual configured TGs.
	if system != nil && talkgroup == nil && len(call.Patches) > 0 {
		originalTalkgroupId := talkgroupId

		// Try each patched talkgroup to find one that exists in the system
		for _, patchedTgId := range call.Patches {
			if patchedTgId == 0 {
				continue // Skip zero/invalid TGIDs
			}

			if patchedTalkgroup, ok := system.Talkgroups.GetTalkgroupByRef(patchedTgId); ok {
				// Found a valid patched talkgroup - use it as the primary
				talkgroup = patchedTalkgroup
				talkgroupId = patchedTgId

				// Add the original patch TGID to the patches array if it's not already there
				// This preserves it for display and search purposes
				if originalTalkgroupId > 0 && originalTalkgroupId != patchedTgId {
					// Check if it's not already in the patches array
					alreadyInPatches := false
					for _, existingPatch := range call.Patches {
						if existingPatch == originalTalkgroupId {
							alreadyInPatches = true
							break
						}
					}
					if !alreadyInPatches {
						call.Patches = append(call.Patches, originalTalkgroupId)
					}
				}

				// Update the call's talkgroup references
				call.Talkgroup = talkgroup
				call.TalkgroupId = talkgroupId
				call.Meta.TalkgroupRef = talkgroupId

				controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("newcall: system=%v patch=%v resolved to talkgroup=%v file=%v",
					system.SystemRef, originalTalkgroupId, talkgroupId, call.AudioFilename))

				break // Use the first valid patched talkgroup found
			}
		}
	}

	if system == nil || talkgroup == nil {
		logCall(call, LogLevelWarn, "no matching system/talkgroup")
		return
	}

	// Verify system.Id is set (required for talkgroup lookup)
	if system.Id == 0 {
		logCall(call, LogLevelInfo, "dropped - incomplete data (system ID is 0)")
		return
	}

	// CRITICAL: Ensure talkgroup.Id is set before WriteCall (WriteCall uses it on line 641)
	// If Id is still 0, query the database to get it
	if call.Talkgroup != nil && call.Talkgroup.Id == 0 && call.Talkgroup.TalkgroupRef > 0 && system != nil && system.Id > 0 {
		// Use cache to resolve talkgroup ID
		if id, ok := controller.IdLookupsCache.GetTalkgroupId(system.Id, call.Talkgroup.TalkgroupRef); ok {
			call.Talkgroup.Id = id
			talkgroup.Id = id
		}
	}

	// Final safety check - if talkgroup.Id is still 0, drop the call as incomplete data
	if call.Talkgroup != nil && call.Talkgroup.Id == 0 {
		logCall(call, LogLevelInfo, "dropped - incomplete data (talkgroup ID is 0)")
		return
	}

	// Determine site by frequency if not already set
	if call.SiteRef == "" && system != nil && system.Sites != nil && call.Frequency > 0 {
		if site, ok := system.Sites.GetSiteByFrequency(call.Frequency); ok {
			call.SiteRef = site.SiteRef
		}
	}

	if !controller.Options.DisableDuplicateDetection && (system == nil || system.DuplicateDetectionEnabled) &&
		(call.Talkgroup == nil || !call.Talkgroup.DuplicateDetectionExclude) {
		// ── Duplicate detection ──────────────────────────────────────────────
		// Pass 1–2: server receivedAt (cache + DB). Pass 3: radio/P25 timestamp.
		// Soft RID on all passes: known different radio IDs are kept. Feeder /
		// API key are never part of ingest matching.

		windowMs := controller.Options.DuplicateTimestampWindow
		source := callPrimarySource(call)

		// Core has already chosen one copy per transmission, and a site that
		// reconnects uploads its backlog back to back, so arrival time says
		// nothing about a Core upload. Only the radio timestamp pass applies.
		arrivalChecks := call.CoreRecordingId == ""

		// Pass 1: in-memory cache — catches simultaneous arrivals before either
		// has been written to the database (closes the race window).
		if arrivalChecks && !call.IsDuplicate && controller.DedupCache != nil && call.System != nil && call.Talkgroup != nil {
			if controller.DedupCache.CheckAndMarkReceivedAt(call.System.Id, call.Talkgroup.Id, source) {
				logCall(call, LogLevelWarn, "duplicate (receivedAt cache)")
				call.IsDuplicate = true
			}
		}

		// Pass 2: database — catches near-simultaneous arrivals where the first
		// call was already committed before the second arrived.
		if arrivalChecks && !call.IsDuplicate {
			isDupRA, raErr := controller.Calls.CheckDuplicateByReceivedAt(call, controller.Database, windowMs)
			if raErr != nil {
				logError(raErr)
			} else if isDupRA {
				logCall(call, LogLevelWarn, "duplicate (receivedAt db)")
				call.IsDuplicate = true
			}
		}

		// Pass 3: radio timestamp — last check for delayed multi-site copies.
		if !call.IsDuplicate {
			radioWin := controller.Options.DuplicateRadioTimestampWindow
			// A Core upload is one transmission, so a short call just before it is not its copy.
			var spanMs int64
			if call.CoreRecordingId != "" {
				if seconds, err := controller.getCallDuration(call); err == nil && seconds > 0 {
					spanMs = int64(seconds * 1000)
				}
			}
			isDupTS, tsErr := controller.Calls.CheckDuplicateByTimestamp(call, controller.Database, radioWin, spanMs)
			if tsErr != nil {
				logError(tsErr)
			} else if isDupTS {
				logCall(call, LogLevelWarn, "duplicate (radio timestamp)")
				call.IsDuplicate = true
			}
		}

		// Pass 4: a held Core recording uploaded after its site lost the server.
		if !call.IsDuplicate && call.CoreFallback {
			if seconds, err := controller.getCallDuration(call); err == nil && seconds > 0 {
				isCovered, covErr := controller.Calls.CheckCoveredByStoredCall(call, controller.Database, int64(seconds*1000))
				if covErr != nil {
					logError(covErr)
				} else if isCovered {
					logCall(call, LogLevelWarn, "duplicate (inside a stored call)")
					call.IsDuplicate = true
				}
			}
		}
	}

	// Continue processing after duplicate detection
	controller.processCallAfterDuplicateCheck(call)
}

// processCallAfterDuplicateCheck processes a call after duplicate detection has passed
// This is used both for immediate processing and for queued secondary calls
func (controller *Controller) processCallAfterDuplicateCheck(call *Call) {
	var system *System

	logCall := func(call *Call, level string, msg string) {
		if call.System != nil && call.Talkgroup != nil {
			controller.Logs.LogEvent(level, fmt.Sprintf("[%s] [%s] %s", call.System.Label, call.Talkgroup.Label, msg))
		}
	}

	logError := func(err error) {
		call.CoreRejectReason = err.Error()
		logCall(call, "error", err.Error())
	}

	// Drop duplicates — no DB write, no downstream, no transcription.
	if call.IsDuplicate {
		logCall(call, LogLevelInfo, fmt.Sprintf("duplicate dropped: %s", call.AudioFilename))
		return
	}

	if call.System != nil {
		system = call.System
	}

	// Snapshot RAW audio for tone detection (must run on unprocessed signal before AAC conversion).
	rawAudio := make([]byte, len(call.Audio))
	copy(rawAudio, call.Audio)
	rawAudioMime := call.AudioMime
	shouldDetectTones := call.Talkgroup != nil && call.Talkgroup.ToneDetectionEnabled && len(call.Talkgroup.ToneSets) > 0

	// Stage 2: Snapshot audio for transcription (before AAC conversion).
	call.OriginalAudio = make([]byte, len(call.Audio))
	copy(call.OriginalAudio, call.Audio)
	call.OriginalAudioMime = call.AudioMime

	// Stage 4: Encode audio to AAC/M4A for storage and streaming.
	if convertErr := controller.FFMpeg.Convert(call, controller.Systems, controller.Tags, controller.Options.AudioConversion); convertErr != nil {
		controller.Logs.LogEvent(LogLevelWarn, convertErr.Error())
	}

	// Probe duration on the converted audio before WriteCall so audioDuration is
	// stored and live/search clients can show length (issue #377 / #372).
	if _, durErr := controller.getCallDuration(call); durErr != nil {
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to probe call duration before write: %v", durErr))
	}

	if id, err := controller.Calls.WriteCall(call, controller.Database); err == nil {
		call.Id = id
		call.CoreAccepted = true
		// After writing, query the database to get the talkgroup ID that was actually written
		// This ensures we have the correct database ID for logging (like v6 did)
		// First try to get from cache, fallback to database query if needed
		var dbTalkgroupId uint64
		if call.Talkgroup != nil && system != nil && call.Talkgroup.TalkgroupRef > 0 && system.Id > 0 {
			if id, ok := controller.IdLookupsCache.GetTalkgroupId(system.Id, call.Talkgroup.TalkgroupRef); ok {
				dbTalkgroupId = id
				call.Talkgroup.Id = dbTalkgroupId
			} else {
				// Fallback to database query if not in cache
				query := fmt.Sprintf(`SELECT "talkgroupId" FROM "calls" WHERE "callId" = %d`, call.Id)
				if err := controller.Database.Sql.QueryRow(query).Scan(&dbTalkgroupId); err == nil && dbTalkgroupId > 0 {
					call.Talkgroup.Id = dbTalkgroupId
				}
			}
		}
		logCall(call, "info", "success")

		// Ensure Units are populated from Meta.UnitRefs before emitting
		// This ensures source information is available when calls are sent
		if len(call.Units) == 0 && len(call.Meta.UnitRefs) > 0 {
			for _, unitRef := range call.Meta.UnitRefs {
				call.Units = append(call.Units, CallUnit{
					UnitRef: unitRef,
					Offset:  0,
				})
			}
		}

		// IMMEDIATE: Emit call to clients (users can play NOW - zero delay)
		controller.EmitCall(call)

		// Tone detection runs after WriteCall so call.Id is valid for DB updates, pending tones, and orphan alerts.
		// Transcription waits on toneDone so MinCallDuration can see detected tones (bypass / remaining-after-tones).
		var toneDone <-chan struct{}
		if shouldDetectTones {
			done := make(chan struct{})
			toneDone = done
			toneDetectionCall := *call
			toneDetectionCall.Audio = rawAudio
			toneDetectionCall.AudioMime = rawAudioMime
			go func() {
				defer close(done)
				controller.processToneDetectionAsync(&toneDetectionCall, call)
			}()
		}

		// Auto-learn tone sets from raw ingest audio (does not require configured tone sets).
		if toneAutoLearnEnabled(call) {
			learnCall := *call
			learnCall.Audio = rawAudio
			learnCall.AudioMime = rawAudioMime
			go controller.processToneAutoLearnAsync(&learnCall, call, "")
		}

		// Queue transcription with tone-aware decision
		go controller.queueTranscriptionIfNeeded(call, toneDone)

		// Note: Pending tones are checked and attached AFTER transcription completes
		// This ensures we only attach pending tones to calls that actually have voice (not tone-only)
		// See transcription_queue.go where checkAndAttachPendingTones is called after transcription confirms voice
	} else {
		logError(err)
	}
}

// purgeLegacyDuplicates deletes isDuplicate=true rows that were written before
// duplicates were dropped at ingest. Runs once at startup in a background goroutine,
// deleting in small batches so it never holds a long table lock.
func (controller *Controller) purgeLegacyDuplicates() {
	const batchSize = 100
	const pause = 250 * time.Millisecond

	var isPostgres bool
	if controller.Database != nil && controller.Database.Sql != nil {
		var version string
		_ = controller.Database.Sql.QueryRow("SELECT version()").Scan(&version)
		isPostgres = len(version) > 0 && version[:1] == "P" // "PostgreSQL ..."
	}

	total := 0
	for {
		var (
			n   int64
			err error
		)
		if isPostgres {
			n, err = controller.Calls.deleteCalls(controller.Database,
				fmt.Sprintf(`DELETE FROM "calls" WHERE "callId" IN (SELECT "callId" FROM "calls" WHERE "isDuplicate" = true LIMIT %d)`, batchSize),
			)
		} else {
			var res sql.Result
			res, err = controller.Database.Sql.Exec(
				fmt.Sprintf(`DELETE FROM "calls" WHERE "isDuplicate" = 1 LIMIT %d`, batchSize),
			)
			if err == nil {
				n, _ = res.RowsAffected()
			}
		}
		if err != nil {
			controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("purgeLegacyDuplicates: %v", err))
			return
		}
		if n == 0 {
			break
		}
		total += int(n)
		time.Sleep(pause)
	}
	if total > 0 {
		controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("purgeLegacyDuplicates: removed %d legacy duplicate rows", total))
	}
}

// processToneDetectionAsync runs tone detection asynchronously and updates the original call object
func (controller *Controller) processToneDetectionAsync(toneDetectionCall *Call, originalCall *Call) {
	// Ensure a real database callId (detection is started after WriteCall; this guards legacy races).
	if toneDetectionCall.Id == 0 && originalCall != nil && originalCall.Id > 0 {
		toneDetectionCall.Id = originalCall.Id
	}
	if toneDetectionCall.Id == 0 && originalCall != nil {
		for i := 0; i < 100 && originalCall.Id == 0; i++ {
			time.Sleep(2 * time.Millisecond)
		}
		if originalCall.Id > 0 {
			toneDetectionCall.Id = originalCall.Id
		}
	}

	startTime := time.Now()
	systemId := uint64(0)
	if toneDetectionCall.System != nil {
		systemId = toneDetectionCall.System.Id
	}
	talkgroupRef := uint(0)
	if toneDetectionCall.Talkgroup != nil {
		talkgroupRef = toneDetectionCall.Talkgroup.TalkgroupRef
	}

	if toneDetectionCall.Id == 0 {
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("tone detection skipped: call id not assigned (system=%d, talkgroup=%d)", systemId, talkgroupRef))
		return
	}

	// Run tone detection on the temporary call
	controller.processToneDetection(toneDetectionCall)

	duration := time.Since(startTime)

	// Log completion time for monitoring
	if controller.DebugLogger != nil {
		controller.DebugLogger.LogToneDetection(toneDetectionCall.Id, systemId, talkgroupRef,
			fmt.Sprintf("Detection completed in %v (audio: %d bytes)", duration, len(toneDetectionCall.Audio)))
	}

	// Log warning if detection took longer than expected (>5 seconds)
	if duration > 5*time.Second {
		controller.Logs.LogEvent(LogLevelWarn,
			fmt.Sprintf("tone detection took %v for call %d (system=%d, talkgroup=%d, audio=%d bytes) - may indicate performance issue",
				duration, toneDetectionCall.Id, systemId, talkgroupRef, len(toneDetectionCall.Audio)))
	}

	// Propagate tone results back to the original call.
	if toneDetectionCall.ToneSequence != nil {
		originalCall.ToneSequence = toneDetectionCall.ToneSequence
		originalCall.HasTones = toneDetectionCall.HasTones
	}
	// Propagate the cached duration so transcription and other downstream
	// checks don't re-invoke ffprobe on the same audio.
	if toneDetectionCall.Duration > 0 && originalCall.Duration == 0 {
		originalCall.Duration = toneDetectionCall.Duration
	}
}

// processToneDetection processes tone detection for a call (async, doesn't block)
func (controller *Controller) processToneDetection(call *Call) {
	// Debug logging to diagnose why tone detection isn't running
	systemId := uint64(0)
	if call.System != nil {
		systemId = call.System.Id
	}

	if call.Talkgroup == nil {
		return
	}

	if !call.Talkgroup.ToneDetectionEnabled {
		return
	}

	if len(call.Talkgroup.ToneSets) == 0 {
		return
	}

	controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("tone detection starting for call %d (system=%d, talkgroup=%d, toneSets=%d, audioSize=%d bytes)", call.Id, systemId, call.Talkgroup.TalkgroupRef, len(call.Talkgroup.ToneSets), len(call.Audio)))

	// Debug log
	if controller.DebugLogger != nil {
		controller.DebugLogger.LogToneDetection(call.Id, systemId, call.Talkgroup.TalkgroupRef, fmt.Sprintf("Starting detection - %d tone sets configured, audio size: %d bytes", len(call.Talkgroup.ToneSets), len(call.Audio)))
	}

	// Fast tone detection (100-500ms typically)
	toneSequence, err := controller.ToneDetector.Detect(call.Audio, call.AudioMime, call.Talkgroup.ToneSets)
	if err != nil {
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("tone detection failed for call %d: %v", call.Id, err))
		if controller.DebugLogger != nil {
			controller.DebugLogger.LogToneDetection(call.Id, systemId, call.Talkgroup.TalkgroupRef,
				fmt.Sprintf("FAILED: %v", err))
		}
		return
	}

	if toneSequence == nil {
		controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("tone detection completed for call %d: no sequence returned", call.Id))
		return
	}

	call.ToneSequence = toneSequence
	call.HasTones = len(toneSequence.Tones) > 0

	if call.HasTones {
		// Log detected tone frequencies
		toneFreqs := make([]string, len(toneSequence.Tones))
		for i, tone := range toneSequence.Tones {
			toneFreqs[i] = fmt.Sprintf("%.1f Hz (%.2fs)", tone.Frequency, tone.Duration)
		}
		audioDuration, err := controller.getCallDuration(call)
		if err != nil {
			controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to get audio duration for call %d: %v", call.Id, err))
			audioDuration = 0.0
		}
		controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("tones detected for call %d: %d tones found - %s (audio: %d bytes, duration: %.2fs)", call.Id, len(toneSequence.Tones), strings.Join(toneFreqs, ", "), len(call.Audio), audioDuration))

		// Save audio file labeled as tone-only (will be updated if voice is found later)
		if controller.DebugLogger != nil {
			go controller.DebugLogger.SaveAudioFile(call.Id, call.Audio, call.AudioMime, "tone-only")
		}

		// Match against configured tone sets - find ALL matches for stacked tones
		matchedToneSets := controller.ToneDetector.MatchToneSets(toneSequence, call.Talkgroup.ToneSets)
		toneSequence.MatchedToneSets = matchedToneSets

		// Debug log each detected tone (after matching, so we can show which tone set matched)
		if controller.DebugLogger != nil {
			for _, tone := range toneSequence.Tones {
				// Find which tone set(s) matched this tone
				matchedLabels := []string{}
				for _, ts := range matchedToneSets {
					// Check if this tone matches this tone set
					baseTol := ts.Tolerance
					actualTol := baseTol
					if baseTol < 1.0 {
						actualTol = baseTol * 500.0
					}

					matched := false
					if tone.ToneType == "A" && ts.ATone != nil {
						if math.Abs(tone.Frequency-ts.ATone.Frequency) <= actualTol {
							matched = true
						}
					} else if tone.ToneType == "B" && ts.BTone != nil {
						if math.Abs(tone.Frequency-ts.BTone.Frequency) <= actualTol {
							matched = true
						}
					} else if tone.ToneType == "Long" && ts.LongTone != nil {
						if math.Abs(tone.Frequency-ts.LongTone.Frequency) <= actualTol {
							matched = true
						}
					}

					if matched {
						matchedLabels = append(matchedLabels, ts.Label)
					}
				}

				matchedStr := "NO_MATCH"
				if len(matchedLabels) > 0 {
					matchedStr = fmt.Sprintf("MATCHED: %s", strings.Join(matchedLabels, ", "))
				}
				controller.DebugLogger.LogToneFrequency(call.Id, tone.Frequency, tone.Duration, len(matchedLabels) > 0, matchedStr)
			}
		}

		// Debug log matched tone sets
		if controller.DebugLogger != nil {
			if len(matchedToneSets) > 0 {
				toneSetLabels := make([]string, len(matchedToneSets))
				for i, ts := range matchedToneSets {
					toneSetLabels[i] = ts.Label
				}
				controller.DebugLogger.LogToneDetection(call.Id, systemId, call.Talkgroup.TalkgroupRef, fmt.Sprintf("MATCHED %d tone sets: %s", len(matchedToneSets), strings.Join(toneSetLabels, ", ")))
			} else {
				controller.DebugLogger.LogToneDetection(call.Id, systemId, call.Talkgroup.TalkgroupRef, "No tone sets matched")
			}
		}

		if len(matchedToneSets) > 0 {
			toneSequence.MatchedToneSet = matchedToneSets[0] // Keep first for backward compatibility
			toneSetLabels := make([]string, len(matchedToneSets))
			for i, ts := range matchedToneSets {
				toneSetLabels[i] = ts.Label
			}
			controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("tone set(s) matched for call %d: %s", call.Id, strings.Join(toneSetLabels, ", ")))
		} else {
			// Log why no match - show what was configured vs what was detected
			controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("tones detected for call %d but no tone set matched", call.Id))
			if len(call.Talkgroup.ToneSets) > 0 && len(toneSequence.Tones) > 0 {
				// Show first few configured tone frequencies for comparison
				sampleToneSets := call.Talkgroup.ToneSets
				if len(sampleToneSets) > 3 {
					sampleToneSets = sampleToneSets[:3]
				}
				for _, ts := range sampleToneSets {
					expectedFreqs := []string{}
					if ts.ATone != nil {
						expectedFreqs = append(expectedFreqs, fmt.Sprintf("A:%.1f", ts.ATone.Frequency))
					}
					if ts.BTone != nil {
						expectedFreqs = append(expectedFreqs, fmt.Sprintf("B:%.1f", ts.BTone.Frequency))
					}
					if ts.LongTone != nil {
						expectedFreqs = append(expectedFreqs, fmt.Sprintf("Long:%.1f", ts.LongTone.Frequency))
					}
					if len(expectedFreqs) > 0 {
						controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("  configured tone set '%s': %s (tolerance: %.1f Hz)", ts.Label, strings.Join(expectedFreqs, ", "), ts.Tolerance))
					}
				}
			}
		}

		// Update call in database (synchronous to ensure HasTones is set before transcription completes)
		// This prevents a race condition where transcription checks for tones before the DB is updated
		controller.updateCallToneSequence(call.Id, toneSequence)

		if len(matchedToneSets) > 0 {
			go controller.remapIncidentIfTranscriptReady(call.Id)
		}

		// IMMEDIATE PRE-ALERT: notify + persist as soon as tones are detected so the
		// Alerts tab matches the phone push (issue #229). Voice/orphan paths reuse
		// the same tone alert row via RecentAlertsCache.
		if len(matchedToneSets) > 0 {
			controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("sending pre-alert notifications for call with %d matched tone sets", len(matchedToneSets)))
			if call.System != nil && call.System.AlertsEnabled && call.Talkgroup != nil && call.Talkgroup.AlertsEnabled {
				go controller.AlertEngine.TriggerPreAlerts(call)
			}
		}

		// If transcription is still pending, we don't know yet if this is tone-only or has voice
		// Store as pending and wait for transcription to complete
		// Only create alerts immediately if we KNOW there's voice (transcript exists)
		if call.TranscriptionStatus != "completed" || call.Transcript == "" {
			// Transcription not done yet, or no transcript - store as pending
			// After transcription completes, we'll check if it's voice or tone-only
			controller.storePendingTones(call, toneSequence)
			controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("tones detected on call %d (transcription pending), storing as pending for talkgroup %d (audio: %d bytes, duration: %.2fs, alert will be created after transcription if voice found)", call.Id, call.Talkgroup.TalkgroupRef, len(call.Audio), audioDuration))
		} else if controller.isToneOnlyCall(call) {
			// Transcription completed but no voice - store as pending for next voice call
			controller.storePendingTones(call, toneSequence)
			controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("tones detected on tone-only call %d, storing as pending for talkgroup %d (audio: %d bytes, duration: %.2fs, no alert created)", call.Id, call.Talkgroup.TalkgroupRef, len(call.Audio), audioDuration))
		} else {
			// Transcription completed and has voice - trigger alert immediately
			if call.System != nil && call.System.AlertsEnabled && call.Talkgroup != nil && call.Talkgroup.AlertsEnabled {
				go controller.AlertEngine.TriggerToneAlerts(call)
			}
		}
	} else {
		controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("tone detection completed for call %d: no tones detected", call.Id))
	}
}

// DisconnectUserClients kicks all active WebSocket clients for a user and sends an error payload.
func (controller *Controller) DisconnectUserClients(userId uint64, reason string) {
	if controller == nil || controller.Clients == nil || userId == 0 {
		return
	}
	if reason == "" {
		reason = "Access revoked"
	}
	controller.Clients.mutex.Lock()
	defer controller.Clients.mutex.Unlock()
	for client := range controller.Clients.Map {
		if client.User == nil || client.User.Id != userId {
			continue
		}
		msg := &Message{Command: MessageCommandError, Payload: reason}
		select {
		case client.Send <- msg:
		default:
		}
		select {
		case controller.Unregister <- client:
		default:
		}
	}
}

// pruneAuthMutexes removes entries from authMutexes for user IDs that no longer exist.
// Called periodically by the scheduler to prevent unbounded map growth.
func (controller *Controller) pruneAuthMutexes() {
	liveIDs := make(map[uint64]struct{})
	for _, u := range controller.Users.GetAllUsers() {
		liveIDs[u.Id] = struct{}{}
	}

	controller.authMutexesMutex.Lock()
	defer controller.authMutexesMutex.Unlock()

	for id := range controller.authMutexes {
		if _, alive := liveIDs[id]; !alive {
			delete(controller.authMutexes, id)
		}
	}
}

// getAudioDuration gets the actual audio duration using ffprobe
// Returns duration in seconds and an error if ffprobe fails
// This function requires ffprobe to be installed and working - no fallback estimation
func (controller *Controller) getAudioDuration(audio []byte, audioMime string) (float64, error) {
	if len(audio) == 0 {
		return 0.0, fmt.Errorf("audio data is empty")
	}

	// Write audio to temp file
	tempDir := os.TempDir()
	ext := ".m4a" // default extension
	if strings.Contains(audioMime, "mp3") || strings.Contains(audioMime, "mpeg") {
		ext = ".mp3"
	} else if strings.Contains(audioMime, "wav") || strings.Contains(audioMime, "wave") {
		ext = ".wav"
	} else if strings.Contains(audioMime, "ogg") {
		ext = ".ogg"
	}

	tempFile := filepath.Join(tempDir, fmt.Sprintf("duration_%d%s", time.Now().UnixNano(), ext))

	if err := os.WriteFile(tempFile, audio, 0644); err != nil {
		return 0.0, fmt.Errorf("failed to write temp file for duration check: %v", err)
	}
	defer os.Remove(tempFile)

	// Use ffprobe to get duration with timeout to prevent hanging
	// ffprobe -v error -show_entries format=duration -of json tempFile
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Read both stream-level and format-level duration. Stream duration is derived
	// from the actual audio frames and is accurate even for SDR Trunk M4A files
	// whose container header (mvhd atom) contains a pre-allocated placeholder
	// duration that doesn't match the real recording length. Format duration is
	// kept as a fallback for formats where stream duration is not reported.
	cmd := exec.CommandContext(ctx, "ffprobe",
		"-v", "error",
		"-select_streams", "a:0",
		"-show_entries", "stream=duration",
		"-show_entries", "format=duration",
		"-of", "json",
		tempFile,
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return 0.0, fmt.Errorf("ffprobe timed out after 5 seconds")
		}
		return 0.0, fmt.Errorf("ffprobe failed to get duration: %v, stderr: %s (make sure ffprobe is installed and in PATH)", err, stderr.String())
	}

	// Parse JSON output — prefer stream duration over format duration.
	var result struct {
		Streams []struct {
			Duration string `json:"duration"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}

	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		return 0.0, fmt.Errorf("failed to parse ffprobe JSON output: %v, stdout: %s", err, stdout.String())
	}

	// Use stream duration when available (more accurate for M4A/SDR Trunk files).
	durationStr := ""
	if len(result.Streams) > 0 && result.Streams[0].Duration != "" && result.Streams[0].Duration != "N/A" {
		durationStr = result.Streams[0].Duration
	} else {
		durationStr = result.Format.Duration
	}

	if durationStr == "" {
		return 0.0, fmt.Errorf("ffprobe returned empty duration field, stdout: %s", stdout.String())
	}

	duration, err := strconv.ParseFloat(durationStr, 64)
	if err != nil {
		return 0.0, fmt.Errorf("failed to parse duration '%s' from ffprobe: %v", durationStr, err)
	}

	return duration, nil
}

// getCallDuration returns the audio duration for a call, computing it with ffprobe on the
// first invocation and caching the result on call.Duration for all subsequent calls.
// This avoids spawning multiple ffprobe processes for the same call across the pipeline.
// We always use call.Audio (the final stored/converted audio) so that audioDuration matches
// what the browser actually plays. OriginalAudio can have incorrect container metadata
// (e.g. SDR Trunk M4A files with pre-allocated duration headers) that diverges from the
// real playable length after AAC re-encoding.
func (controller *Controller) getCallDuration(call *Call) (float64, error) {
	if call.Duration > 0 {
		return call.Duration, nil
	}
	audio := call.Audio
	mime := call.AudioMime
	if len(audio) == 0 {
		audio = call.OriginalAudio
		mime = call.OriginalAudioMime
	}
	d, err := controller.getAudioDuration(audio, mime)
	if err == nil && d > 0 {
		call.Duration = d
		// Persist when we learn duration after the row already exists (tone/transcription
		// path used to leave audioDuration at 0 so Search showed "—").
		if call.Id > 0 && controller.Database != nil && controller.Database.Sql != nil {
			q := fmt.Sprintf(`UPDATE "calls" SET "audioDuration" = %.4f WHERE "callId" = %d AND ("audioDuration" IS NULL OR "audioDuration" = 0)`, d, call.Id)
			if _, uerr := controller.Database.Sql.Exec(q); uerr != nil {
				controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to persist audioDuration for call %d: %v", call.Id, uerr))
			}
		}
	}
	return d, err
}

// isToneOnlyCall determines if a call contains only tones (no voice/audio content)
// This is a heuristic: if the call is very short (< 3 seconds) or will likely not have voice
func (controller *Controller) isToneOnlyCall(call *Call) bool {
	// Heuristic: very short calls (< 3 seconds) are likely tone-only
	// We can refine this later with actual audio analysis
	// For now, if call has tones and no transcript yet, we'll check again after transcription
	// But if it's very short, assume tone-only

	// Check audio duration
	audioDuration, err := controller.getCallDuration(call)
	if err != nil {
		// If we can't get duration, we can't determine if it's tone-only
		// Log the error but don't assume it's tone-only
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to get audio duration for call %d in isToneOnlyCall: %v", call.Id, err))
		return false
	}

	// If call is very short (< 3 seconds), likely tone-only
	if audioDuration < 3.0 {
		return true
	}

	// A non-empty transcript is NOT enough to call this a voice clip. After tone removal the
	// leftover silence/static is often transcribed as filler ("you", "Thank you.", "Bye.").
	// Treating that as voice fires the tone alert on the junk transcript and leaves the real
	// dispatch voice call (which follows) with no tones to attach. Require real dispatch voice.
	if strings.TrimSpace(call.Transcript) != "" {
		if controller.isVoiceForToneAlerts(call.Transcript) {
			return false
		}
		controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf(
			"call %d: transcript %q after tone removal is not dispatch voice, treating as tone-only (pending for voice call)",
			call.Id, strings.TrimSpace(call.Transcript),
		))
		return true
	}

	// If transcription is already completed with no transcript, it's tone-only
	if call.TranscriptionStatus == "completed" && call.Transcript == "" {
		return true
	}

	// Otherwise, we'll check again after transcription completes
	return false
}

// storePendingTones stores tones as pending to attach to subsequent voice call
func (controller *Controller) storePendingTones(call *Call, toneSequence *ToneSequence) {
	if call.System == nil || call.Talkgroup == nil {
		return
	}

	key := fmt.Sprintf("%d:%d", call.System.Id, call.Talkgroup.Id)

	controller.pendingTonesMutex.Lock()
	defer controller.pendingTonesMutex.Unlock()

	// Check if pending tones are "locked" (claimed by an ongoing transcription)
	// If locked, store in "nextPending" slot to be promoted after lock clears
	existing, exists := controller.pendingTones[key]
	if exists && existing != nil && existing.Locked {
		// Pending tones are locked by an ongoing transcription
		// Store these new tones in the "next pending" slot
		// They'll become the new pending tones after the current transcription completes
		nextKey := key + ":next"

		controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("pending tones for talkgroup %d are locked, storing call %d tones in next slot", call.Talkgroup.TalkgroupRef, call.Id))

		// Check if there's already a "next pending" - merge with it (stacked tones for next incident)
		nextPending, nextExists := controller.pendingTones[nextKey]
		if !nextExists || nextPending == nil {
			// Create new "next pending"
			controller.pendingTones[nextKey] = &PendingToneSequence{
				ToneSequence: toneSequence,
				CallId:       call.Id,
				Timestamp:    call.Timestamp.UnixMilli(), // Use call timestamp, not processing time
				SystemId:     call.System.Id,
				TalkgroupId:  call.Talkgroup.Id,
				Locked:       false, // Next pending is not locked yet
			}
			controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("stored call %d tones in next pending slot for talkgroup %d", call.Id, call.Talkgroup.TalkgroupRef))
		} else {
			// Check if existing next pending tones are too old (expired)
			existingAge := time.Now().UnixMilli() - nextPending.Timestamp
			maxAge := int64(pendingToneTimeoutMinutes) * 60 * 1000 // Convert minutes to milliseconds

			if existingAge > maxAge {
				// Existing next pending tones are too old - replace instead of merge
				ageMinutes := float64(existingAge) / 60000.0
				controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("existing next pending tones for call %d are too old (%.1f minutes), replacing with new tones from call %d", nextPending.CallId, ageMinutes, call.Id))

				controller.pendingTones[nextKey] = &PendingToneSequence{
					ToneSequence: toneSequence,
					CallId:       call.Id,
					Timestamp:    call.Timestamp.UnixMilli(), // Use call timestamp, not processing time
					SystemId:     call.System.Id,
					TalkgroupId:  call.Talkgroup.Id,
					Locked:       false,
				}
			} else {
				// Merge with existing "next pending" (multiple tone-only calls for next incident)
				controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("merging next pending: call %d (existing) + call %d (new)", nextPending.CallId, call.Id))
				mergedSequence := controller.mergePendingTones(nextPending.ToneSequence, toneSequence)
				nextPending.ToneSequence = mergedSequence
				nextPending.CallId = call.Id // Update to most recent call
				// IMPORTANT: Keep the original timestamp! Don't update to now, or it may be AFTER the voice call that's already transcribing
				// nextPending.Timestamp = time.Now().UnixMilli() // DON'T DO THIS - it breaks timestamp comparison
				controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("merged next pending tones for talkgroup %d", call.Talkgroup.TalkgroupRef))
			}
		}

		if controller.DebugLogger != nil {
			controller.DebugLogger.LogPendingTones("NEXT_SLOT", call.Id, call.Talkgroup.TalkgroupRef, "Stored in next pending slot (current pending locked)")
		}
		return
	}

	// Store or merge with existing pending tones (for stacked tones across multiple calls)
	if !exists || existing == nil {
		// Create new pending tone sequence
		controller.pendingTones[key] = &PendingToneSequence{
			ToneSequence: toneSequence,
			CallId:       call.Id,
			Timestamp:    call.Timestamp.UnixMilli(), // Use call timestamp, not processing time
			SystemId:     call.System.Id,
			TalkgroupId:  call.Talkgroup.Id,
		}

		// Debug log
		if controller.DebugLogger != nil {
			toneSetLabels := []string{}
			if toneSequence.MatchedToneSets != nil {
				for _, ts := range toneSequence.MatchedToneSets {
					if ts != nil {
						toneSetLabels = append(toneSetLabels, ts.Label)
					}
				}
			}
			controller.DebugLogger.LogPendingTones("STORED", call.Id, call.Talkgroup.TalkgroupRef, fmt.Sprintf("New pending tones stored | ToneSets: %v", toneSetLabels))
		}

		controller.scheduleOrphanedToneCheck(key, call.Id, call.Timestamp.UnixMilli())

		// Cross-talkgroup voice association (Scenario 2).
		// If this talkgroup is configured to watch a different talkgroup for its voice dispatch,
		// register a second pending-tones entry keyed by the linked talkgroup's DB ID.
		// The mutex is still held here, so we look up the linked ID under the lock (fast PK query).
		if call.Talkgroup.LinkedVoiceTalkgroupRef > 0 {
			// Use cache to resolve linked talkgroup ID
			if linkedTalkgroupId, ok := controller.IdLookupsCache.GetTalkgroupId(call.System.Id, call.Talkgroup.LinkedVoiceTalkgroupRef); ok && linkedTalkgroupId > 0 {
				windowSecs := call.Talkgroup.LinkedVoiceWindowSeconds
				if windowSecs == 0 {
					windowSecs = 30 // sensible default: 30-second look-forward window
				}
				crossKey := fmt.Sprintf("%d:%d", call.System.Id, linkedTalkgroupId)
				controller.pendingTones[crossKey] = &PendingToneSequence{
					ToneSequence:            toneSequence,
					CallId:                  call.Id,
					Timestamp:               call.Timestamp.UnixMilli(),
					SystemId:                call.System.Id,
					TalkgroupId:             linkedTalkgroupId,
					WindowSeconds:           windowSecs,
					MinVoiceDurationSeconds: call.Talkgroup.LinkedVoiceMinDurationSeconds,
					CrossTalkgroupSourceKey: key,
				}
				controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf(
					"cross-talkgroup watch registered: tones from talkgroup %d will attach to voice on talkgroup ref %d (id=%d) within %ds (min duration: %ds)",
					call.Talkgroup.TalkgroupRef, call.Talkgroup.LinkedVoiceTalkgroupRef, linkedTalkgroupId, windowSecs, call.Talkgroup.LinkedVoiceMinDurationSeconds,
				))
			} else {
				controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf(
					"cross-talkgroup watch: could not resolve linkedVoiceTalkgroupRef %d for talkgroup %d (not in cache)",
					call.Talkgroup.LinkedVoiceTalkgroupRef, call.Talkgroup.TalkgroupRef,
				))
			}
		}
	} else {
		// Check if existing pending tones are too old (expired)
		existingAge := time.Now().UnixMilli() - existing.Timestamp
		maxAge := int64(pendingToneTimeoutMinutes) * 60 * 1000 // Convert minutes to milliseconds

		if existingAge > maxAge {
			// Existing pending tones are too old - replace instead of merge
			ageMinutes := float64(existingAge) / 60000.0
			controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("existing pending tones for call %d are too old (%.1f minutes), replacing with new tones from call %d", existing.CallId, ageMinutes, call.Id))

			controller.pendingTones[key] = &PendingToneSequence{
				ToneSequence: toneSequence,
				CallId:       call.Id,
				Timestamp:    call.Timestamp.UnixMilli(), // Use call timestamp, not processing time
				SystemId:     call.System.Id,
				TalkgroupId:  call.Talkgroup.Id,
			}

			if controller.DebugLogger != nil {
				controller.DebugLogger.LogPendingTones("REPLACED", call.Id, call.Talkgroup.TalkgroupRef, fmt.Sprintf("Replaced expired pending tones from call %d (age: %.1f min)", existing.CallId, ageMinutes))
			}

			controller.scheduleOrphanedToneCheck(key, call.Id, call.Timestamp.UnixMilli())
			return
		}

		// Existing pending tones are fresh enough to merge
		// Log that we're merging with existing pending tones
		existingToneSetLabels := []string{}
		if existing.ToneSequence.MatchedToneSets != nil {
			for _, ts := range existing.ToneSequence.MatchedToneSets {
				if ts != nil {
					existingToneSetLabels = append(existingToneSetLabels, ts.Label)
				}
			}
		}
		newToneSetLabels := []string{}
		if toneSequence.MatchedToneSets != nil {
			for _, ts := range toneSequence.MatchedToneSets {
				if ts != nil {
					newToneSetLabels = append(newToneSetLabels, ts.Label)
				}
			}
		}
		controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("merging pending tones: call %d (existing: %s) + call %d (new: %s)", existing.CallId, strings.Join(existingToneSetLabels, ", "), call.Id, strings.Join(newToneSetLabels, ", ")))

		// Debug log
		if controller.DebugLogger != nil {
			controller.DebugLogger.LogPendingTones("MERGED", call.Id, call.Talkgroup.TalkgroupRef, fmt.Sprintf("Merging with existing call %d | Existing: %v | New: %v", existing.CallId, existingToneSetLabels, newToneSetLabels))
		}

		// Merge tones from multiple calls (stacked tones)
		// Combine all tones from both sequences
		combinedTones := append(existing.ToneSequence.Tones, toneSequence.Tones...)

		// Update to use the most recent tone sequence structure but with combined tones
		existing.ToneSequence.Tones = combinedTones

		// Accumulate ALL matched tone sets across calls (don't overwrite, merge)
		// Create a map to track unique tone set IDs
		matchedToneSetMap := make(map[string]*ToneSet)

		// Add existing matched tone sets
		if existing.ToneSequence.MatchedToneSets != nil {
			for _, ts := range existing.ToneSequence.MatchedToneSets {
				if ts != nil && ts.Id != "" {
					matchedToneSetMap[ts.Id] = ts
				}
			}
		}
		// Also check the singular MatchedToneSet for backward compatibility
		if existing.ToneSequence.MatchedToneSet != nil && existing.ToneSequence.MatchedToneSet.Id != "" {
			matchedToneSetMap[existing.ToneSequence.MatchedToneSet.Id] = existing.ToneSequence.MatchedToneSet
		}

		// Add new matched tone sets
		if toneSequence.MatchedToneSets != nil {
			for _, ts := range toneSequence.MatchedToneSets {
				if ts != nil && ts.Id != "" {
					matchedToneSetMap[ts.Id] = ts
				}
			}
		}
		// Also check the singular MatchedToneSet for backward compatibility
		if toneSequence.MatchedToneSet != nil && toneSequence.MatchedToneSet.Id != "" {
			matchedToneSetMap[toneSequence.MatchedToneSet.Id] = toneSequence.MatchedToneSet
		}

		// Convert map back to slice
		if len(matchedToneSetMap) > 0 {
			existing.ToneSequence.MatchedToneSets = make([]*ToneSet, 0, len(matchedToneSetMap))
			for _, ts := range matchedToneSetMap {
				existing.ToneSequence.MatchedToneSets = append(existing.ToneSequence.MatchedToneSets, ts)
			}
			// Set first one for backward compatibility
			existing.ToneSequence.MatchedToneSet = existing.ToneSequence.MatchedToneSets[0]

			// Log final merged result
			mergedToneSetLabels := make([]string, len(existing.ToneSequence.MatchedToneSets))
			for i, ts := range existing.ToneSequence.MatchedToneSets {
				mergedToneSetLabels[i] = ts.Label
			}
			controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("merged pending tones result: %d tone set(s) - %s", len(existing.ToneSequence.MatchedToneSets), strings.Join(mergedToneSetLabels, ", ")))
		}

		// Reset the orphan timer to the latest tone clip in the stack (earlier goroutines exit via timestamp mismatch).
		controller.refreshPendingStackAnchor(key, existing, call.Id, call.Timestamp.UnixMilli())
	}
}

// scheduleOrphanedToneCheck starts a timer that creates DB tone alerts if no voice call claims pending tones.
func (controller *Controller) scheduleOrphanedToneCheck(key string, callId uint64, anchorTimestamp int64) {
	if callId == 0 || anchorTimestamp == 0 {
		return
	}
	go controller.checkOrphanedTones(key, callId, anchorTimestamp)
}

// refreshPendingStackAnchor moves the stack anchor to the latest tone clip and resets the orphan timer.
func (controller *Controller) refreshPendingStackAnchor(key string, pending *PendingToneSequence, callId uint64, anchorTimestamp int64) {
	if pending == nil || callId == 0 || anchorTimestamp == 0 {
		return
	}
	pending.CallId = callId
	pending.Timestamp = anchorTimestamp
	controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("pending tone stack for %s: anchor moved to call %d (orphan timer reset to %ds)", key, callId, orphanedToneAlertSeconds))
	controller.scheduleOrphanedToneCheck(key, callId, anchorTimestamp)
}

// mergeNextPendingIntoCurrent merges the :next slot into the active pending entry after transcription unlock.
func (controller *Controller) mergeNextPendingIntoCurrent(key string, current, next *PendingToneSequence) {
	if current == nil || next == nil {
		return
	}
	current.ToneSequence = controller.mergePendingTones(current.ToneSequence, next.ToneSequence)
	controller.refreshPendingStackAnchor(key, current, next.CallId, next.Timestamp)
}

// mergePendingTones merges two tone sequences together (for stacked tones across multiple calls)
func (controller *Controller) mergePendingTones(existing *ToneSequence, new *ToneSequence) *ToneSequence {
	if existing == nil {
		return new
	}
	if new == nil {
		return existing
	}

	// Combine all tones from both sequences
	combinedTones := append(existing.Tones, new.Tones...)

	// Create merged sequence with combined tones
	merged := &ToneSequence{
		Tones:           combinedTones,
		ATone:           existing.ATone,          // Keep first detected A-tone
		BTone:           existing.BTone,          // Keep first detected B-tone
		LongTone:        existing.LongTone,       // Keep first detected long tone
		MatchedToneSet:  existing.MatchedToneSet, // Will be updated below
		MatchedToneSets: []*ToneSet{},
	}

	// Accumulate ALL matched tone sets across calls (don't overwrite, merge)
	matchedToneSetMap := make(map[string]*ToneSet)

	// Add existing matched tone sets
	if existing.MatchedToneSets != nil {
		for _, ts := range existing.MatchedToneSets {
			if ts != nil && ts.Id != "" {
				matchedToneSetMap[ts.Id] = ts
			}
		}
	}
	if existing.MatchedToneSet != nil && existing.MatchedToneSet.Id != "" {
		matchedToneSetMap[existing.MatchedToneSet.Id] = existing.MatchedToneSet
	}

	// Add new matched tone sets
	if new.MatchedToneSets != nil {
		for _, ts := range new.MatchedToneSets {
			if ts != nil && ts.Id != "" {
				matchedToneSetMap[ts.Id] = ts
			}
		}
	}
	if new.MatchedToneSet != nil && new.MatchedToneSet.Id != "" {
		matchedToneSetMap[new.MatchedToneSet.Id] = new.MatchedToneSet
	}

	// Convert map back to slice
	if len(matchedToneSetMap) > 0 {
		merged.MatchedToneSets = make([]*ToneSet, 0, len(matchedToneSetMap))
		for _, ts := range matchedToneSetMap {
			merged.MatchedToneSets = append(merged.MatchedToneSets, ts)
		}
		// Voice attach uses the most recent tone-page match (closest preceding page).
		if new.MatchedToneSet != nil {
			merged.MatchedToneSet = new.MatchedToneSet
		} else if existing.MatchedToneSet != nil {
			merged.MatchedToneSet = existing.MatchedToneSet
		} else if len(merged.MatchedToneSets) > 0 {
			merged.MatchedToneSet = merged.MatchedToneSets[0]
		}
	}

	return merged
}

// waitForCoreVoice holds the orphan alert while SDRTrunk Core is still collecting
// a call on the tones' talkgroup that started after them, and while that call
// transcribes (when it claims the tones). It reports whether it waited.
func (controller *Controller) waitForCoreVoice(key string, call *Call, anchorTimestamp int64) bool {
	if call == nil || call.System == nil || call.Talkgroup == nil {
		return false
	}
	core := controller.core()
	system, talkgroup := int(call.System.SystemRef), int(call.Talkgroup.TalkgroupRef)
	deadline := time.Now().Add(orphanedToneCoreGraceSeconds * time.Second)
	collecting := func() bool { return core.pendingAfter(system, talkgroup, anchorTimestamp) }
	transcribing := func() bool {
		controller.pendingTonesMutex.Lock()
		defer controller.pendingTonesMutex.Unlock()
		pending, exists := controller.pendingTones[key]
		return exists && pending != nil && pending.Locked && pending.Timestamp == anchorTimestamp
	}
	if !collecting() {
		return false
	}
	waited := false
	for (collecting() || transcribing()) && time.Now().Before(deadline) {
		if !waited {
			controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("pending tone stack for %s: voice call still being collected from SDRTrunk sites, holding the orphan alert up to %ds", key, orphanedToneCoreGraceSeconds))
			waited = true
		}
		time.Sleep(2 * time.Second)
	}
	return waited
}

// checkOrphanedTones waits after the stack anchor timestamp and checks if pending tones are still unclaimed.
// Stale invocations exit when refreshPendingStackAnchor advances pending.Timestamp.
func (controller *Controller) checkOrphanedTones(key string, callId uint64, timestamp int64) {
	time.Sleep(time.Duration(orphanedToneAlertSeconds) * time.Second)

	controller.pendingTonesMutex.Lock()
	pending, exists := controller.pendingTones[key]
	controller.pendingTonesMutex.Unlock()

	if !exists || pending == nil {
		// Tones were already attached or expired - nothing to do
		return
	}

	// If the stack anchor moved (another tone clip merged), this timer is stale.
	if pending.Timestamp != timestamp {
		return
	}

	loadCallId := pending.CallId
	if loadCallId == 0 {
		loadCallId = callId
	}
	if loadCallId == 0 {
		controller.Logs.LogEvent(LogLevelWarn, "orphaned tones: no valid call id on pending entry, cannot trigger alert")
		return
	}

	// Tones have been sitting for 60 seconds without new tones or voice call
	// Trigger an alert for the tone-only call
	controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("orphaned tones detected after %d seconds for call %d - triggering alert without voice", orphanedToneAlertSeconds, loadCallId))

	if controller.DebugLogger != nil {
		controller.DebugLogger.LogPendingTones("ORPHANED", loadCallId, 0, "Tones pending for 60+ seconds without voice - triggering alert")
	}

	// Load the original call that had the tones (use pending.CallId — updated on stacked-tone merges)
	call, err := controller.Calls.GetCall(loadCallId)
	if err != nil || call == nil {
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to load orphaned tone call %d: %v", loadCallId, err))
		return
	}

	if controller.waitForCoreVoice(key, call, timestamp) {
		controller.pendingTonesMutex.Lock()
		pending, exists = controller.pendingTones[key]
		controller.pendingTonesMutex.Unlock()
		if !exists || pending == nil || pending.Timestamp != timestamp {
			return
		}
	}

	// Ensure the call has the merged pending tone sequence (stacked pages accumulate multiple tone sets)
	if pending.ToneSequence != nil {
		call.ToneSequence = pending.ToneSequence
		call.HasTones = len(pending.ToneSequence.Tones) > 0
		if len(pending.ToneSequence.MatchedToneSets) > 0 || pending.ToneSequence.MatchedToneSet != nil {
			controller.updateCallToneSequence(loadCallId, pending.ToneSequence)
		}
	}

	// Set a special transcript to indicate no voice was available.
	// Also replace filler left over from tone removal ("you", "Thank you.") - that is not
	// dispatch voice and must not be forwarded downstream as the alert's transcript.
	if strings.TrimSpace(call.Transcript) == "" || !controller.isVoiceForToneAlerts(call.Transcript) {
		call.Transcript = "TONES DETECTED - NO VOICE CALL AVAILABLE"

		// Update the call in the database with this transcript
		query := fmt.Sprintf(`UPDATE "calls" SET "transcript" = '%s', "transcriptionStatus" = 'completed' WHERE "callId" = %d`,
			escapeQuotes(call.Transcript), loadCallId)
		if _, err := controller.Database.Sql.Exec(query); err != nil {
			controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to update orphaned call transcript: %v", err))
		}
	}

	// Orphan alert is final for this stack — expire pending so late voice cannot attach stale tone sets.
	controller.clearPendingToneStack(key, pending)

	// Trigger tone alerts for this orphaned call
	if controller.AlertEngine != nil && call.System != nil && call.System.AlertsEnabled && call.Talkgroup != nil && call.Talkgroup.AlertsEnabled {
		go controller.AlertEngine.TriggerToneAlerts(call)
	}
}

// clearPendingToneStack removes pending tone entries for a talkgroup after orphan (or other terminal events).
func (controller *Controller) clearPendingToneStack(key string, pending *PendingToneSequence) {
	controller.cancelWaitingShortCall(key)

	controller.pendingTonesMutex.Lock()
	delete(controller.pendingTones, key)
	delete(controller.pendingTones, key+":next")
	if pending != nil && pending.CrossTalkgroupSourceKey != "" {
		delete(controller.pendingTones, pending.CrossTalkgroupSourceKey)
		delete(controller.pendingTones, pending.CrossTalkgroupSourceKey+":next")
	}
	for k, p := range controller.pendingTones {
		if p != nil && p.CrossTalkgroupSourceKey == key {
			delete(controller.pendingTones, k)
			delete(controller.pendingTones, k+":next")
		}
	}
	controller.pendingTonesMutex.Unlock()

	controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("cleared pending tones for %s after orphan alert", key))
}

// checkAndAttachPendingTones checks if there are pending tones for this call's talkgroup and attaches them if this is a voice call
func (controller *Controller) checkAndAttachPendingTones(call *Call) bool {
	if call.System == nil || call.Talkgroup == nil {
		return false
	}

	// Don't attach pending tones if this call already has its own tones detected AND they matched a tone set
	// A call with matched tones means it's either a tone-only call (handled separately)
	// or a call that starts with tones (should keep its own tones, not overwrite with pending)
	// However, if the call has tones that didn't match any tone set, we should still attach pending tones that do match
	if call.HasTones && call.ToneSequence != nil && call.ToneSequence.MatchedToneSets != nil && len(call.ToneSequence.MatchedToneSets) > 0 {
		return false
	}

	// Resolve System.Id and Talkgroup.Id if they're 0 (needed for key lookup)
	systemId := call.System.Id
	talkgroupId := call.Talkgroup.Id

	if systemId == 0 && call.System.SystemRef > 0 {
		// Use cache to resolve system ID
		if id, ok := controller.IdLookupsCache.GetSystemId(call.System.SystemRef); ok {
			systemId = id
		} else {
			controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("checkAndAttachPendingTones: failed to resolve systemId from systemRef %d", call.System.SystemRef))
			return false
		}
	}

	if talkgroupId == 0 && call.Talkgroup.TalkgroupRef > 0 && systemId > 0 {
		// Use cache to resolve talkgroup ID
		if id, ok := controller.IdLookupsCache.GetTalkgroupId(systemId, call.Talkgroup.TalkgroupRef); ok {
			talkgroupId = id
		} else {
			controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("checkAndAttachPendingTones: failed to resolve talkgroupId from talkgroupRef %d", call.Talkgroup.TalkgroupRef))
			return false
		}
	}

	if systemId == 0 || talkgroupId == 0 {
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("checkAndAttachPendingTones: systemId=%d or talkgroupId=%d is 0, cannot lookup pending tones", systemId, talkgroupId))
		return false
	}

	key := fmt.Sprintf("%d:%d", systemId, talkgroupId)

	controller.pendingTonesMutex.Lock()
	pending, exists := controller.pendingTones[key]
	controller.pendingTonesMutex.Unlock()

	if !exists || pending == nil {
		return false
	}

	// Check if pending tones are still valid (within time window).
	// Cross-talkgroup entries use their own per-entry WindowSeconds; same-TGID entries use the global timeout.
	now := time.Now().UnixMilli()
	ageMinutes := float64(now-pending.Timestamp) / (1000.0 * 60.0)

	expired := false
	if pending.WindowSeconds > 0 {
		// Cross-talkgroup entry: use the tighter per-entry window
		ageSeconds := float64(now-pending.Timestamp) / 1000.0
		if ageSeconds > float64(pending.WindowSeconds) {
			expired = true
		}
	} else if ageMinutes > float64(pendingToneTimeoutMinutes) {
		expired = true
	}

	if expired {
		controller.pendingTonesMutex.Lock()
		delete(controller.pendingTones, key)
		// For cross-talkgroup entries, also clean up the source talkgroup's pending entry
		if pending.CrossTalkgroupSourceKey != "" {
			delete(controller.pendingTones, pending.CrossTalkgroupSourceKey)
		}
		controller.pendingTonesMutex.Unlock()
		return false
	}

	// CRITICAL: Only attach pending tones to calls that came AFTER the tone call
	// Pending tones should never attach to pre-announcements or calls with earlier timestamps
	// Use timestamps instead of IDs because tone calls may have CallId=0 (not yet saved to database)
	callTimestamp := call.Timestamp.UnixMilli()
	if callTimestamp < pending.Timestamp {
		controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("skipping pending tone attachment: call %d (timestamp %d) came before pending tones (timestamp %d)", call.Id, callTimestamp, pending.Timestamp))
		return false
	}

	// Check if there's a waiting short call - if so, cancel it since we have a longer call now
	controller.cancelWaitingShortCall(key)

	// Check if this call has voice (transcript exists or will exist)
	hasVoice := controller.callHasVoice(call)

	if !hasVoice {
		return false
	}

	// Cross-talkgroup minimum duration check: filter out mic clicks on the linked voice channel.
	// Only applies when the pending entry has MinVoiceDurationSeconds > 0 (cross-TGID entries).
	if pending.MinVoiceDurationSeconds > 0 {
		dur, durErr := controller.getCallDuration(call)
		if durErr != nil || dur < float64(pending.MinVoiceDurationSeconds) {
			controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf(
				"cross-talkgroup: skipping voice call %d (%.1fs) — shorter than minimum %.0fs, treating as mic click",
				call.Id, dur, float64(pending.MinVoiceDurationSeconds),
			))
			return false
		}
	}

	// This is a voice call without its own tones - attach pending tones
	call.ToneSequence = pending.ToneSequence
	call.HasTones = pending.ToneSequence != nil && len(pending.ToneSequence.Tones) > 0

	// Cooldown is configured on the talkgroup where tones were detected.
	if pending.CrossTalkgroupSourceKey != "" {
		parts := strings.Split(pending.CrossTalkgroupSourceKey, ":")
		if len(parts) == 2 {
			if id, err := strconv.ParseUint(parts[1], 10, 64); err == nil {
				call.ToneSourceTalkgroupId = id
			}
		}
	} else {
		call.ToneSourceTalkgroupId = pending.TalkgroupId
	}

	// Use the matched tone sets that were already accumulated during merging
	// Do NOT re-match here (neither A-B pairs nor long tones), as merging tones from multiple calls can cause false matches
	// where A-tones from one call incorrectly pair with B-tones from another call
	// The mergePendingTones function already preserves all valid matches from individual calls
	if call.ToneSequence != nil && call.ToneSequence.MatchedToneSets != nil && len(call.ToneSequence.MatchedToneSets) > 0 {
		// Ensure backward compatibility - set first matched tone set
		if call.ToneSequence.MatchedToneSet == nil && len(call.ToneSequence.MatchedToneSets) > 0 {
			call.ToneSequence.MatchedToneSet = call.ToneSequence.MatchedToneSets[0]
		}

		toneSetLabels := make([]string, len(call.ToneSequence.MatchedToneSets))
		for i, ts := range call.ToneSequence.MatchedToneSets {
			toneSetLabels[i] = ts.Label
		}
		controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("attached matched tone set(s) from merged pending tones: %s", strings.Join(toneSetLabels, ", ")))

		// Debug log
		if controller.DebugLogger != nil {
			controller.DebugLogger.LogToneAttachment(call.Id, pending.CallId, call.Talkgroup.TalkgroupRef, ageMinutes, toneSetLabels)
			// Save audio file labeled as tone+voice
			go controller.DebugLogger.SaveAudioFile(call.Id, call.Audio, call.AudioMime, "tone+voice")
		}
	}

	// Persist attached tones before incident mapping reloads the call from the DB.
	controller.updateCallToneSequence(call.Id, pending.ToneSequence)

	// Clear pending tones (only attach to FIRST voice call)
	controller.pendingTonesMutex.Lock()
	delete(controller.pendingTones, key)

	// Check if there are "next pending" tones waiting (arrived during lock)
	// Promote them to current pending for the next voice call
	// For cross-talkgroup entries, also remove the source talkgroup's pending entry so that
	// a voice call later arriving on the tone talkgroup itself does not fire a second alert.
	if pending.CrossTalkgroupSourceKey != "" {
		delete(controller.pendingTones, pending.CrossTalkgroupSourceKey)
		controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf(
			"cross-talkgroup: cleaned up source pending entry %q after voice call %d claimed tones",
			pending.CrossTalkgroupSourceKey, call.Id,
		))
	}

	nextKey := key + ":next"
	if nextPending, nextExists := controller.pendingTones[nextKey]; nextExists && nextPending != nil {
		// Promote next pending to current pending
		controller.pendingTones[key] = nextPending
		delete(controller.pendingTones, nextKey)
		controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("promoted next pending tones to current pending for talkgroup %d (from call %d)", call.Talkgroup.Id, nextPending.CallId))

		if controller.DebugLogger != nil {
			toneSetLabels := []string{}
			if nextPending.ToneSequence != nil && nextPending.ToneSequence.MatchedToneSets != nil {
				for _, ts := range nextPending.ToneSequence.MatchedToneSets {
					if ts != nil {
						toneSetLabels = append(toneSetLabels, ts.Label)
					}
				}
			}
			controller.DebugLogger.LogPendingTones("PROMOTED", nextPending.CallId, call.Talkgroup.TalkgroupRef, fmt.Sprintf("Next pending promoted to current | ToneSets: %v", toneSetLabels))
		}
	}
	controller.pendingTonesMutex.Unlock()

	audioDuration, err := controller.getCallDuration(call)
	if err != nil {
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to get audio duration for call %d: %v", call.Id, err))
		audioDuration = 0.0
	}
	controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("attached pending tones from call %d to voice call %d (talkgroup %d, age: %.2f minutes, audio: %d bytes, duration: %.2fs)", pending.CallId, call.Id, call.Talkgroup.Id, ageMinutes, len(call.Audio), audioDuration))

	// Note: Do NOT trigger alerts here - alerts will be triggered after transcription completes
	// This function may be called before transcription completes, so we wait to ensure voice exists

	return true
}

const (
	minVoiceDurationSeconds = 5.0
	minVoiceWordCount       = 8
	minVoiceCharCount       = 30
)

// callHasVoice determines if a call contains voice/audio content (not just tones)
func (controller *Controller) callHasVoice(call *Call) bool {
	// If call already has a transcript, check if it's voice for tone-alert attach (lenient for short dispatch).
	if call.Transcript != "" {
		return controller.isVoiceForToneAlerts(call.Transcript)
	}

	// If transcription is completed with no transcript, it's tone-only
	if call.TranscriptionStatus == "completed" && (call.Transcript == "" || len(call.Transcript) <= 10) {
		return false
	}

	// Get audio duration
	audioDuration, err := controller.getCallDuration(call)
	if err != nil {
		// If we can't get duration, we can't determine if it has voice
		// Log the error but assume it might have voice if transcription is in progress
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to get audio duration for call %d in callHasVoice: %v", call.Id, err))
		// If transcription is pending or in progress, assume it might have voice
		if call.TranscriptionStatus == "pending" || call.TranscriptionStatus == "processing" {
			return true
		}
		return false
	}

	// If transcription is pending or in progress, assume it will have voice
	// (tone-only calls usually don't get transcribed unless they have tones)
	if call.TranscriptionStatus == "pending" || call.TranscriptionStatus == "processing" {
		// Longer calls likely have voice
		return audioDuration >= minVoiceDurationSeconds
	}

	// Default: assume call might have voice if it's longer than tone-only threshold
	return audioDuration >= minVoiceDurationSeconds
}

// cleanTranscript removes known hallucination patterns from a transcript
// Returns the cleaned transcript and a flag indicating if any patterns were removed
func (controller *Controller) cleanTranscript(transcript string, callId uint64) (cleanedTranscript string, hadHallucinations bool) {
	if transcript == "" {
		return transcript, false
	}

	patterns := controller.Options.TranscriptionConfig.HallucinationPatterns
	if len(patterns) == 0 {
		return transcript, false
	}

	cleanedTranscript = transcript
	removedPatterns := []string{}

	// Case-insensitive removal of each pattern
	for _, pattern := range patterns {
		if pattern == "" {
			continue
		}

		patternUpper := strings.ToUpper(strings.TrimSpace(pattern))
		transcriptUpper := strings.ToUpper(cleanedTranscript)

		if strings.Contains(transcriptUpper, patternUpper) {
			// Remove the pattern (case-insensitive)
			// Find all occurrences and remove them while preserving case of surrounding text
			result := strings.Builder{}
			searchIn := cleanedTranscript

			// Simple case-insensitive replacement
			for {
				idx := strings.Index(strings.ToUpper(searchIn), patternUpper)
				if idx == -1 {
					result.WriteString(searchIn)
					break
				}

				// Write everything before the pattern
				result.WriteString(searchIn[:idx])
				// Skip the pattern
				searchIn = searchIn[idx+len(pattern):]
			}

			cleanedTranscript = result.String()
			removedPatterns = append(removedPatterns, pattern)
		}
	}

	// Clean up extra whitespace
	if len(removedPatterns) > 0 {
		cleanedTranscript = strings.Join(strings.Fields(cleanedTranscript), " ")
		cleanedTranscript = strings.TrimSpace(cleanedTranscript)

		if controller.DebugLogger != nil {
			controller.DebugLogger.WriteLog(fmt.Sprintf("[HALLUCINATION_CLEAN] Call=%d | Original: %q | Cleaned: %q | Removed: %v",
				callId, transcript, cleanedTranscript, removedPatterns))
		}

		return cleanedTranscript, true
	}

	return transcript, false
}

// transcriptLooksLikeTonesOnly detects empty transcripts, tone hallucinations (BEEP), and
// repeating-character / same-word patterns. Used by both keyword and tone-alert voice checks.
func (controller *Controller) transcriptLooksLikeTonesOnly(transcript string) bool {
	if transcript == "" {
		return true
	}

	transcript = strings.TrimSpace(transcript)
	if len(transcript) < 10 {
		return true
	}

	transcriptUpper := strings.ToUpper(transcript)
	runes := []rune(transcriptUpper)
	if len(runes) > 0 {
		charCounts := make(map[rune]int)
		for _, r := range runes {
			if r != ' ' && r != '\n' && r != '\r' && r != '\t' {
				charCounts[r]++
			}
		}

		totalChars := 0
		maxCount := 0
		for _, count := range charCounts {
			totalChars += count
			if count > maxCount {
				maxCount = count
			}
		}

		if totalChars > 0 && float64(maxCount)/float64(totalChars) > 0.7 {
			return true
		}
	}

	words := strings.Fields(transcriptUpper)
	uniqueWords := make(map[string]bool)
	for _, word := range words {
		if len(word) > 1 {
			uniqueWords[word] = true
		}
	}

	if len(uniqueWords) < 2 && len(words) >= 3 {
		return true
	}

	return false
}

// isVoiceForToneAlerts decides whether a transcript is dispatch voice for pending-tone attach
// and tone DB alerts. Accepts short pages (e.g. station + box) that fail the 8-word isActualVoice rule.
// Keyword alerts and other paths still use isActualVoice.
func (controller *Controller) isVoiceForToneAlerts(transcript string) bool {
	if controller.transcriptLooksLikeTonesOnly(transcript) {
		return false
	}
	// Check meaningful short dispatch before isActualVoice so we do not require 8 words for tone attach.
	if controller.hasMeaningfulVoiceContent(transcript) {
		return true
	}
	return controller.isActualVoice(transcript)
}

// isActualVoice determines if a transcript contains actual voice content (not just tones being transcribed)
func (controller *Controller) isActualVoice(transcript string) bool {
	if controller.transcriptLooksLikeTonesOnly(transcript) {
		if controller.DebugLogger != nil {
			controller.DebugLogger.LogVoiceDetection(0, strings.TrimSpace(transcript), false, "Tone-like transcript")
		}
		return false
	}

	transcriptUpper := strings.ToUpper(strings.TrimSpace(transcript))
	words := strings.Fields(transcriptUpper)
	if len(words) < 8 {
		controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("transcript has too few words (%d), likely not voice", len(words)))
		if controller.DebugLogger != nil {
			controller.DebugLogger.LogVoiceDetection(0, transcriptUpper, false, fmt.Sprintf("Too few words (%d)", len(words)))
		}
		return false
	}

	uniqueWords := make(map[string]bool)
	for _, word := range words {
		if len(word) > 1 {
			uniqueWords[word] = true
		}
	}

	if controller.DebugLogger != nil {
		controller.DebugLogger.LogVoiceDetection(0, transcriptUpper, true, fmt.Sprintf("Valid voice: %d words, %d unique", len(words), len(uniqueWords)))
	}

	return true
}

func (controller *Controller) hasMeaningfulVoiceContent(transcript string) bool {
	trimmed := strings.TrimSpace(transcript)
	if len(trimmed) >= minVoiceCharCount {
		return true
	}

	words := strings.Fields(trimmed)
	return len(words) >= minVoiceWordCount
}

// updateCallToneSequence persists tone sequence and hasTones on the call row.
func (controller *Controller) updateCallToneSequence(callId uint64, toneSequence *ToneSequence) {
	toneSequenceJson, err := SerializeToneSequence(toneSequence)
	if err != nil {
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to serialize tone sequence: %v", err))
		return
	}

	if toneSequenceJson == "" {
		toneSequenceJson = "{}"
	}

	hasTones := toneSequence != nil && len(toneSequence.Tones) > 0

	query := fmt.Sprintf(`UPDATE "calls" SET "toneSequence" = $1, "hasTones" = %t WHERE "callId" = %d`, hasTones, callId)
	if controller.Database.Config.DbType == DbTypePostgresql {
		_, err = controller.Database.Sql.Exec(query, toneSequenceJson)
	} else {
		query = fmt.Sprintf(`UPDATE "calls" SET "toneSequence" = ?, "hasTones" = %t WHERE "callId" = %d`, hasTones, callId)
		_, err = controller.Database.Sql.Exec(query, toneSequenceJson)
	}

	if err != nil {
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to update tone sequence for call %d: %v", callId, err))
	}
}

// storeWaitingShortCall stores a short voice call with pending tones and starts a 15-second timer
// If no longer call arrives within 15 seconds, pending tones will be attached to this short call
func (controller *Controller) storeWaitingShortCall(call *Call, pending *PendingToneSequence) {
	if call.System == nil || call.Talkgroup == nil {
		return
	}

	key := fmt.Sprintf("%d:%d", call.System.Id, call.Talkgroup.Id)

	controller.waitingShortCallsMutex.Lock()
	defer controller.waitingShortCallsMutex.Unlock()

	// Cancel any existing waiting short call for this talkgroup
	if existing, exists := controller.waitingShortCalls[key]; exists && existing != nil {
		if existing.Timer != nil {
			existing.Timer.Stop()
		}
		if existing.CancelChan != nil {
			select {
			case existing.CancelChan <- true:
			default:
			}
		}
	}

	// Create cancel channel for this waiting call
	cancelChan := make(chan bool, 1)

	// Create a timer that will attach to the short call after 15 seconds
	timer := time.AfterFunc(15*time.Second, func() {
		// Check if we were cancelled
		select {
		case <-cancelChan:
			return // Was cancelled, do nothing
		default:
		}

		controller.waitingShortCallsMutex.Lock()
		waiting, stillExists := controller.waitingShortCalls[key]
		controller.waitingShortCallsMutex.Unlock()

		if !stillExists || waiting == nil || waiting.Call == nil {
			return
		}

		// Reload call from database to get latest state
		shortCall, err := controller.Calls.GetCall(waiting.Call.Id)
		if err != nil || shortCall == nil {
			controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to reload short call %d for tone attachment", waiting.Call.Id))
			return
		}

		// 15 seconds passed - attach pending tones to the short call
		shortCall.ToneSequence = waiting.PendingTones.ToneSequence
		shortCall.HasTones = waiting.PendingTones.ToneSequence != nil && len(waiting.PendingTones.ToneSequence.Tones) > 0

		if shortCall.ToneSequence != nil && shortCall.ToneSequence.MatchedToneSets != nil && len(shortCall.ToneSequence.MatchedToneSets) > 0 {
			if shortCall.ToneSequence.MatchedToneSet == nil {
				shortCall.ToneSequence.MatchedToneSet = shortCall.ToneSequence.MatchedToneSets[0]
			}

			toneSetLabels := make([]string, len(shortCall.ToneSequence.MatchedToneSets))
			for i, ts := range shortCall.ToneSequence.MatchedToneSets {
				toneSetLabels[i] = ts.Label
			}
			controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("15 seconds elapsed - attaching pending tones to short call %d: %s", shortCall.Id, strings.Join(toneSetLabels, ", ")))
		}

		// Update call in database with attached tones
		controller.updateCallToneSequence(shortCall.Id, waiting.PendingTones.ToneSequence)
		if strings.TrimSpace(shortCall.Transcript) != "" {
			go controller.remapIncidentIfTranscriptReady(shortCall.Id)
		}

		// Clear pending tones
		controller.pendingTonesMutex.Lock()
		delete(controller.pendingTones, key)
		controller.pendingTonesMutex.Unlock()

		// Clear waiting short call
		controller.waitingShortCallsMutex.Lock()
		delete(controller.waitingShortCalls, key)
		controller.waitingShortCallsMutex.Unlock()

		// Trigger tone alerts for the short call
		if shortCall.System != nil && shortCall.System.AlertsEnabled && shortCall.Talkgroup != nil && shortCall.Talkgroup.AlertsEnabled {
			go controller.AlertEngine.TriggerToneAlerts(shortCall)
		}
	})

	// Store the waiting short call
	controller.waitingShortCalls[key] = &WaitingShortCall{
		Call:         call,
		PendingTones: pending,
		Timer:        timer,
		CancelChan:   cancelChan,
	}

	controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("stored short call %d (transcript: %d words) - waiting 15 seconds for longer voice call", call.Id, len(strings.Fields(call.Transcript))))
}

// cancelWaitingShortCall cancels any waiting short call for the given talkgroup
func (controller *Controller) cancelWaitingShortCall(key string) {
	controller.waitingShortCallsMutex.Lock()
	defer controller.waitingShortCallsMutex.Unlock()

	if waiting, exists := controller.waitingShortCalls[key]; exists && waiting != nil {
		if waiting.Timer != nil {
			waiting.Timer.Stop()
		}
		if waiting.CancelChan != nil {
			select {
			case waiting.CancelChan <- true:
			default:
			}
		}
		delete(controller.waitingShortCalls, key)
		controller.Logs.LogEvent(LogLevelInfo, "cancelled waiting short call - longer voice call arrived")
	}
}

// clearPendingState clears all pending tones and waiting short calls on server startup
// This ensures a clean state after an unexpected shutdown
func (controller *Controller) clearPendingState() {
	// Clear pending tones
	controller.pendingTonesMutex.Lock()
	pendingCount := len(controller.pendingTones)
	controller.pendingTones = make(map[string]*PendingToneSequence)
	controller.pendingTonesMutex.Unlock()

	// Clear waiting short calls and cancel any timers
	controller.waitingShortCallsMutex.Lock()
	waitingCount := len(controller.waitingShortCalls)
	for _, waiting := range controller.waitingShortCalls {
		if waiting != nil {
			if waiting.Timer != nil {
				waiting.Timer.Stop()
			}
			if waiting.CancelChan != nil {
				select {
				case waiting.CancelChan <- true:
				default:
				}
			}
		}
	}
	controller.waitingShortCalls = make(map[string]*WaitingShortCall)
	controller.waitingShortCallsMutex.Unlock()

	if pendingCount > 0 || waitingCount > 0 {
		controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("cleared %d pending tone sequences and %d waiting short calls on startup", pendingCount, waitingCount))
	}
}

// resetStuckTranscriptions resets any calls stuck in "processing" status back to "pending"
// This handles cases where the server was shut down while transcription was in progress
func (controller *Controller) resetStuckTranscriptions() {
	var query string
	if controller.Database.Config.DbType == DbTypePostgresql {
		query = `UPDATE "calls" SET "transcriptionStatus" = 'pending' WHERE "transcriptionStatus" = 'processing'`
	} else {
		query = `UPDATE "calls" SET "transcriptionStatus" = 'pending' WHERE "transcriptionStatus" = 'processing'`
	}

	result, err := controller.Database.Sql.Exec(query)
	if err != nil {
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to reset stuck transcriptions: %v", err))
		return
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to get rows affected for stuck transcription reset: %v", err))
		return
	}

	if rowsAffected > 0 {
		controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("reset %d calls from 'processing' to 'pending' status on startup", rowsAffected))
	}
}

// markTranscriptionSkipped records that a call was deliberately never queued
// for transcription (too short, no alert/tone/keyword/auto-learn reason,
// alerts disabled, etc.) so it doesn't sit at the 'pending' default forever —
// 'pending' should only mean "queued and waiting," not "will never run."
func (controller *Controller) markTranscriptionSkipped(callId uint64, reason string) {
	reason = escapeQuotes(reason)
	if len(reason) > 500 {
		reason = reason[:500]
	}
	query := fmt.Sprintf(`UPDATE "calls" SET "transcriptionStatus" = 'skipped', "transcriptionFailureReason" = '%s' WHERE "callId" = %d AND "transcriptionStatus" = 'pending'`, reason, callId)
	if _, err := controller.Database.Sql.Exec(query); err != nil {
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to mark call %d transcription skipped: %v", callId, err))
	}
}

// markTranscriptionFailed records a real error that prevented queueing (e.g.
// ffprobe failure) as 'failed' rather than leaving the call stuck at
// 'pending' — 'failed' calls are already surfaced/retryable via the admin
// transcription-failures tool, unlike deliberate 'skipped' calls.
func (controller *Controller) markTranscriptionFailed(callId uint64, reason string) {
	reason = escapeQuotes(reason)
	if len(reason) > 500 {
		reason = reason[:500]
	}
	query := fmt.Sprintf(`UPDATE "calls" SET "transcriptionStatus" = 'failed', "transcriptionFailureReason" = '%s' WHERE "callId" = %d AND "transcriptionStatus" = 'pending'`, reason, callId)
	if _, err := controller.Database.Sql.Exec(query); err != nil {
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to mark call %d transcription failed: %v", callId, err))
	}
}

// callToneDurationSeconds is the span of audio occupied by detected tones
// (latest tone end time). Falls back to summed durations when EndTime is unset.
func callToneDurationSeconds(call *Call) float64 {
	if call == nil || !call.HasTones || call.ToneSequence == nil {
		return 0
	}
	var end float64
	var sum float64
	for _, tone := range call.ToneSequence.Tones {
		sum += tone.Duration
		if tone.EndTime > end {
			end = tone.EndTime
		}
	}
	if end > 0 {
		return end
	}
	return sum
}

// effectiveTranscriptionAudioSeconds is the audio length that should be compared
// against MinCallDuration — full clip, or remaining after known tones.
func effectiveTranscriptionAudioSeconds(audioDuration float64, call *Call) float64 {
	toneDuration := callToneDurationSeconds(call)
	if toneDuration <= 0 {
		return audioDuration
	}
	remaining := audioDuration - toneDuration
	if remaining < 0 {
		return 0
	}
	return remaining
}

// bypassMinCallDurationForCall reports whether MinCallDuration should be skipped.
// Talkgroup-level AlertingTalkgroup and ToneDetectionEnabled both bypass (same
// idea as "always STT this channel"). User alert preferences alone do not.
// Tone-only clips are still skipped via remaining-after-tones / tone removal.
func bypassMinCallDurationForCall(call *Call) bool {
	if call == nil || call.Talkgroup == nil {
		return false
	}
	return call.Talkgroup.AlertingTalkgroup || call.Talkgroup.ToneDetectionEnabled
}

// transcriptionDurationDecision evaluates MinCallDuration / tone-only floors.
// When skip is true, reason is a short machine-readable skip reason.
func (controller *Controller) transcriptionDurationDecision(call *Call, minDuration float64) (skip bool, reason string, audioDuration float64, err error) {
	audioDuration, err = controller.getCallDuration(call)
	if err != nil {
		return true, fmt.Sprintf("ffprobe_error: %v", err), 0, err
	}
	effective := effectiveTranscriptionAudioSeconds(audioDuration, call)
	const minRemainingAfterTones = 2.0

	// Tone-heavy clips with almost no speech left — never worth STT.
	if callToneDurationSeconds(call) > 0 && effective < minRemainingAfterTones {
		return true, fmt.Sprintf("tone_only_remaining (%.1fs < %.1fs)", effective, minRemainingAfterTones), audioDuration, nil
	}
	// Alerting / tone-detection talkgroups bypass the admin min-duration floor.
	// Plain talkgroups still honor minDuration.
	if bypassMinCallDurationForCall(call) {
		return false, "", audioDuration, nil
	}
	if minDuration > 0 && effective < minDuration {
		return true, fmt.Sprintf("duration_below_minimum (%.1fs < %.1fs)", effective, minDuration), audioDuration, nil
	}
	return false, "", audioDuration, nil
}

const toneDetectionWaitTimeout = 4 * time.Second

// waitForToneDetectionBeforeTranscription blocks until tone detection finishes
// (or times out) so duration decisions see HasTones / remaining-after-tones.
func (controller *Controller) waitForToneDetectionBeforeTranscription(call *Call, toneDone <-chan struct{}) {
	if toneDone == nil {
		return
	}
	select {
	case <-toneDone:
	case <-time.After(toneDetectionWaitTimeout):
		id := uint64(0)
		if call != nil {
			id = call.Id
		}
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf(
			"tone detection wait timed out after %s for call %d — applying duration gate without tones",
			toneDetectionWaitTimeout, id))
	}
}

// queueTranscriptionIfNeeded queues transcription when TranscribeAllCalls is on, or when
// at least one alert / auto-learn reason applies for this talkgroup.
// toneDone is closed when async tone detection finishes; pass nil when tones are not being detected.
func (controller *Controller) queueTranscriptionIfNeeded(call *Call, toneDone <-chan struct{}) {
	if call.Talkgroup != nil && call.Talkgroup.TranscriptionExclude {
		controller.markTranscriptionSkipped(call.Id, "transcription_excluded")
		return
	}

	transcribeAll := controller.Options.TranscriptionConfig.TranscribeAllCalls

	// Admin-level gate (skipped when TranscribeAllCalls — use talkgroup TranscriptionExclude to opt out)
	if !transcribeAll {
		if call.System != nil && !call.System.AlertsEnabled {
			controller.markTranscriptionSkipped(call.Id, "system_alerts_disabled")
			return
		}
		if call.Talkgroup != nil && !call.Talkgroup.AlertsEnabled {
			controller.markTranscriptionSkipped(call.Id, "talkgroup_alerts_disabled")
			return
		}
	}

	// Check if Hydra transcription is enabled and call has transmission_id
	controller.Options.mutex.Lock()
	hydraEnabled := controller.Options.HydraTranscriptionEnabled
	hydraAPIKey := controller.Options.HydraAPIKey
	controller.Options.mutex.Unlock()

	if hydraEnabled && hydraAPIKey != "" && call.TransmissionId != "" {
		// Same duration gate as local STT — Hydra previously skipped MinCallDuration.
		minDuration := controller.Options.TranscriptionConfig.MinCallDuration
		go func() {
			controller.waitForToneDetectionBeforeTranscription(call, toneDone)
			if skipToneOnlyTranscription(call) {
				controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("skipping Hydra transcription for call %d: no_tone_match (transcribeOnToneOnly)", call.Id))
				controller.markTranscriptionSkipped(call.Id, "no_tone_match")
				return
			}
			skip, reason, audioDuration, err := controller.transcriptionDurationDecision(call, minDuration)
			if err != nil {
				controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("ffprobe failed for call %d (will skip Hydra transcription): %v", call.Id, err))
				controller.markTranscriptionFailed(call.Id, reason)
				return
			}
			if skip {
				if strings.HasPrefix(reason, "tone_only_remaining") {
					controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("skipping Hydra transcription for call %d: %s (total %.1fs)", call.Id, reason, audioDuration))
					updateQuery := fmt.Sprintf(`UPDATE "calls" SET "transcriptionStatus" = 'completed' WHERE "callId" = %d`, call.Id)
					controller.Database.Sql.Exec(updateQuery)
					return
				}
				controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("skipping Hydra transcription for call %d: %s (total %.1fs)", call.Id, reason, audioDuration))
				controller.markTranscriptionSkipped(call.Id, reason)
				return
			}

			var dbTransmissionId string
			verifyQuery := `SELECT "transmissionId" FROM "calls" WHERE "callId" = $1`
			if controller.Database.Config.DbType != DbTypePostgresql {
				verifyQuery = `SELECT "transmissionId" FROM "calls" WHERE "callId" = ?`
			}
			if qerr := controller.Database.Sql.QueryRow(verifyQuery, call.Id).Scan(&dbTransmissionId); qerr != nil {
				controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to verify transmission_id for call %d: %v, using in-memory value", call.Id, qerr))
				dbTransmissionId = call.TransmissionId
			}
			transmissionIdToUse := dbTransmissionId
			if transmissionIdToUse == "" {
				transmissionIdToUse = call.TransmissionId
			}
			if transmissionIdToUse == "" {
				controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("skipping Hydra transcription for call %d: no transmission_id found", call.Id))
				controller.markTranscriptionFailed(call.Id, "hydra_missing_transmission_id")
				return
			}
			if controller.HydraTranscriptionRetrievalQueue == nil {
				log.Printf("queueTranscriptionIfNeeded: initializing Hydra retrieval queue for call %d", call.Id)
				controller.HydraTranscriptionRetrievalQueue = NewHydraTranscriptionRetrievalQueue(controller)
			}
			controller.HydraTranscriptionRetrievalQueue.QueueJob(HydraTranscriptionRetrievalJob{
				CallId:         call.Id,
				TransmissionId: transmissionIdToUse,
				RequestId:      call.RequestId,
				QueuedAt:       time.Now(),
			})
			controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("queued call %d for Hydra transcription retrieval (transmission_id=%s)", call.Id, transmissionIdToUse))
		}()
		return // Skip normal transcription queue
	}

	// Lazily initialize the transcription queue if enabled but not started yet
	if controller.TranscriptionQueue == nil && controller.Options.TranscriptionConfig.Enabled {
		controller.Logs.LogEvent(LogLevelInfo, "transcription queue not initialized starting now due to incoming call")
		controller.TranscriptionQueue = NewTranscriptionQueue(controller, controller.Options.TranscriptionConfig)
	}
	if controller.TranscriptionQueue == nil || !controller.Options.TranscriptionConfig.Enabled {
		return
	}

	priority := 50
	minDuration := controller.Options.TranscriptionConfig.MinCallDuration

	// Duration check (and tone-only floor) always runs async so ffprobe never
	// blocks the ingest path. Wait for tone detection when in flight so
	// remaining-after-tones can skip pure tone pages. AlertingTalkgroup and
	// ToneDetectionEnabled bypass MinCallDuration; plain talkgroups honor it.
	go func() {
		controller.waitForToneDetectionBeforeTranscription(call, toneDone)
		if skipToneOnlyTranscription(call) {
			controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("skipping transcription for call %d: no_tone_match (transcribeOnToneOnly)", call.Id))
			controller.markTranscriptionSkipped(call.Id, "no_tone_match")
			return
		}
		skip, reason, audioDuration, err := controller.transcriptionDurationDecision(call, minDuration)
		if err != nil {
			controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("ffprobe failed for call %d (will skip transcription): %v", call.Id, err))
			controller.markTranscriptionFailed(call.Id, reason)
			return
		}
		if skip {
			if strings.HasPrefix(reason, "tone_only_remaining") {
				controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("skipping transcription for call %d: %s (total %.1fs)", call.Id, reason, audioDuration))
				// Mark completed so pending-tone attach does not wait forever.
				updateQuery := fmt.Sprintf(`UPDATE "calls" SET "transcriptionStatus" = 'completed' WHERE "callId" = %d`, call.Id)
				controller.Database.Sql.Exec(updateQuery)
				return
			}
			controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("skipping transcription for call %d: %s (total %.1fs)", call.Id, reason, audioDuration))
			controller.markTranscriptionSkipped(call.Id, reason)
			return
		}

		if transcribeAll {
			controller.queueTranscriptionJobIfNeeded(call, priority, []string{"transcribe_all"})
			return
		}
		localReasons := controller.transcriptionReasonsForCall(call)
		if len(localReasons) == 0 {
			controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("no transcription reasons for call %d (system=%d, talkgroup=%d)", call.Id, call.System.Id, call.Talkgroup.Id))
			controller.markTranscriptionSkipped(call.Id, "no_alert_tone_keyword_or_autolearn_reason")
			return
		}
		controller.queueTranscriptionJobIfNeeded(call, priority, localReasons)
	}()
}

// queueTranscriptionJobIfNeeded is a helper to queue a transcription job
// Extracted to allow async duration checking without duplicating queue logic
func (controller *Controller) queueTranscriptionJobIfNeeded(call *Call, priority int, reasons []string) {
	queue := controller.TranscriptionQueue
	if queue != nil {
		// Use original audio for transcription if available (avoids double lossy conversion)
		// Falls back to converted audio if original is not available
		audioToUse := call.Audio
		mimeToUse := call.AudioMime
		if len(call.OriginalAudio) > 0 && call.OriginalAudioMime != "" {
			audioToUse = call.OriginalAudio
			mimeToUse = call.OriginalAudioMime
		}

		queue.QueueJob(TranscriptionJob{
			CallId:        call.Id,
			Audio:         call.Audio, // Keep converted audio for backward compatibility
			AudioMime:     call.AudioMime,
			OriginalAudio: audioToUse, // Preferred audio for transcription
			OriginalMime:  mimeToUse,
			SystemId:      call.System.Id,
			TalkgroupId:   call.Talkgroup.Id,
			Priority:      priority,
			Reasons:       reasons,
		})
	} else {
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("transcription queue became unavailable while processing call %d", call.Id))
	}
}

// skipToneOnlyTranscription is true when the talkgroup is set to STT only on
// tone matches and this call has no matched tones after detection.
func skipToneOnlyTranscription(call *Call) bool {
	if call == nil || call.Talkgroup == nil || !call.Talkgroup.TranscribeOnToneOnly {
		return false
	}
	if call.HasTones {
		return false
	}
	if call.ToneSequence == nil {
		return true
	}
	if len(call.ToneSequence.MatchedToneSets) > 0 || call.ToneSequence.MatchedToneSet != nil {
		return false
	}
	return true
}

func (controller *Controller) transcriptionReasonsForCall(call *Call) []string {
	if call == nil || call.System == nil || call.Talkgroup == nil {
		return nil
	}
	reasons := []string{}
	if call.Talkgroup.AutoLearnToneSets &&
		call.System.AlertsEnabled && call.Talkgroup.AlertsEnabled {
		reasons = append(reasons, "auto_learn_tone_sets")
	}
	if unitLearnEnabled(call) && callHasUnitRefs(call) {
		reasons = append(reasons, "auto_learn_unit_aliases")
	}
	if call.Talkgroup.AlertingTalkgroup {
		if !call.Talkgroup.AlertEveryCall || controller.hasUsersWithAlertsEnabled(call.System.Id, call.Talkgroup.Id) {
			reasons = append(reasons, "alerting_talkgroup")
		}
	}
	if controller.hasUsersWithToneAlerts(call.System.Id, call.Talkgroup.Id) {
		reasons = append(reasons, "tone_alerts")
	}
	if controller.hasUsersWithKeywordAlerts(call.System.Id, call.Talkgroup.Id) {
		reasons = append(reasons, "keyword_alerts")
	}
	return reasons
}

// hasUsersWithAlertsEnabled checks if any user has alertEnabled for this talkgroup.
func (controller *Controller) hasUsersWithAlertsEnabled(systemId uint64, talkgroupId uint64) bool {
	userIds := controller.PreferencesCache.GetUsersForTalkgroup(systemId, talkgroupId)
	for _, userId := range userIds {
		pref := controller.PreferencesCache.GetPreference(userId, systemId, talkgroupId)
		if pref != nil && pref.AlertEnabled {
			return true
		}
	}
	return false
}

// hasUsersWithToneAlerts checks if any user has tone alerts enabled for this talkgroup
func (controller *Controller) hasUsersWithToneAlerts(systemId uint64, talkgroupId uint64) bool {
	// Check cache instead of database
	userIds := controller.PreferencesCache.GetUsersForTalkgroup(systemId, talkgroupId)
	for _, userId := range userIds {
		pref := controller.PreferencesCache.GetPreference(userId, systemId, talkgroupId)
		if pref != nil && pref.AlertEnabled && pref.ToneAlerts {
			return true
		}
	}
	return false
}

// hasUsersWithKeywordAlerts checks if any user has keyword alerts enabled for this talkgroup
func (controller *Controller) hasUsersWithKeywordAlerts(systemId uint64, talkgroupId uint64) bool {
	// Check cache instead of database
	userIds := controller.PreferencesCache.GetUsersForTalkgroup(systemId, talkgroupId)
	for _, userId := range userIds {
		pref := controller.PreferencesCache.GetPreference(userId, systemId, talkgroupId)
		if pref != nil && pref.AlertEnabled && pref.KeywordAlerts {
			return true
		}
	}
	return false
}

func (controller *Controller) LogClientsCount() {
	controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("listeners count is %v", controller.Clients.Count()))
}

func (controller *Controller) ProcessMessage(client *Client, message *Message) error {
	restricted := controller.requiresUserAuth()
	freeAnon := client.User == nil && ((restricted && controller.anonymousAllowed(client.ListenLink)) || client.ListenLink != nil)

	if message.Command == MessageCommandVersion {
		controller.ProcessMessageCommandVersion(client)

	} else if message.Command == MessageCommandPing {
		// Keep-alive; allowed before auth so PNG does not look like a failed PIN.
		select {
		case client.Send <- &Message{Command: MessageCommandPing}:
		default:
		}

	} else if restricted && client.User == nil && message.Command != MessageCommandPin && !freeAnon {
		msg := &Message{Command: MessageCommandPin}
		select {
		case client.Send <- msg:
		default:
		}

	} else if freeAnon && !controller.anonymousCommandAllowed(client, message.Command) {
		return nil

	} else if client.PinExpired && message.Command != MessageCommandPin && message.Command != MessageCommandVersion && message.Command != MessageCommandPing {
		// PIN is expired - ignore all messages except PIN (for re-authentication), Version, and Ping
		// This prevents the client from interacting with the scanner when their subscription is expired
		return nil

	} else if message.Command == MessageCommandCall {
		if !controller.clientHasFeature(client, "liveFeed") && !controller.clientHasFeature(client, "replay") {
			return nil
		}
		if err := controller.ProcessMessageCommandCall(client, message); err != nil {
			return err
		}

	} else if message.Command == MessageCommandConfig {
		// Client is requesting config - only send if not already sent (avoid duplicate config messages)
		// Config is already sent after PIN authentication, so this is usually redundant
		// But send it anyway in case client needs it
		client.SendConfig(controller.Groups, controller.Options, controller.Systems, controller.Tags)

	} else if message.Command == MessageCommandListCall {
		if !controller.clientHasFeature(client, "replay") {
			return nil
		}
		if err := controller.ProcessMessageCommandListCall(client, message); err != nil {
			return err
		}

	} else if message.Command == MessageCommandLivefeedMap {
		if !controller.clientHasFeature(client, "liveFeed") {
			return nil
		}
		controller.ProcessMessageCommandLivefeedMap(client, message)

	} else if message.Command == MessageCommandPin {
		if err := controller.ProcessMessageCommandPin(client, message); err != nil {
			return err
		}

	} else if message.Command == MessageCommandFCMToken {
		log.Printf("FCM command received from %s, payload type=%T", client.GetRemoteAddr(), message.Payload)
		if token, ok := message.Payload.(string); ok && token != "" {
			client.FCMToken = token
			controller.noteListenerMobile(client)
			log.Printf("client %s linked FCM token ...%s", client.GetRemoteAddr(), token[max(0, len(token)-8):])
		} else {
			log.Printf("FCM command: payload not a string or empty")
		}
	}

	return nil
}

func (controller *Controller) anonymousCommandAllowed(client *Client, command any) bool {
	switch command {
	case MessageCommandVersion, MessageCommandPing, MessageCommandConfig, MessageCommandPin:
		return true
	case MessageCommandLivefeedMap:
		return controller.clientHasFeature(client, "liveFeed")
	case MessageCommandCall:
		return controller.clientHasFeature(client, "liveFeed") || controller.clientHasFeature(client, "replay")
	case MessageCommandListCall:
		return controller.clientHasFeature(client, "replay")
	default:
		return false
	}
}

func (controller *Controller) ProcessMessageCommandCall(client *Client, message *Message) error {
	var (
		call   *Call
		callId uint64
		err    error
	)

	switch v := message.Payload.(type) {
	case float64:
		callId = uint64(v)
	case string:
		if i, err := strconv.Atoi(v); err == nil {
			callId = uint64(i)
		} else {
			return err
		}
	}

	// Check if call is still in global delay (blocks all playback until it clears)
	if controller.Delayer.IsCallDelayed(callId) {
		msg := &Message{Command: MessageCommandError, Payload: fmt.Sprintf("call %d is currently delayed and not available for playback", callId)}
		select {
		case client.Send <- msg:
		default:
		}
		return nil
	}

	if call, err = controller.Calls.GetCall(callId); err != nil {
		// Send error message to client instead of just returning error
		msg := &Message{Command: MessageCommandError, Payload: err.Error()}
		select {
		case client.Send <- msg:
		default:
		}
		return nil // Don't return error to prevent connection issues
	}

	// Check user access (includes group access restrictions)
	if controller.scopeRestricted(client) {
		allowed := false
		if client.User != nil {
			allowed = controller.userHasAccess(client.User, call)
		} else if controller.anonymousAllowed(client.ListenLink) {
			allowed = controller.anonymousHasCallAccess(client.ListenLink, call)
		}
		if !allowed {
			msg := &Message{Command: MessageCommandError, Payload: "access denied"}
			select {
			case client.Send <- msg:
			default:
			}
			return nil
		}
	}

	if !controller.callReleasedForClient(client, call) {
		msg := &Message{Command: MessageCommandError, Payload: fmt.Sprintf("call %d is still delayed for your account and not available for playback", callId)}
		select {
		case client.Send <- msg:
		default:
		}
		return nil
	}

	// Enforce per-client download rate limit when the download flag is present.
	if message.Flag == WebsocketCallFlagDownload {
		if client.IsDownloadRateLimited() {
			msg := &Message{
				Command: MessageCommandError,
				Payload: fmt.Sprintf("download rate limit exceeded: max %d downloads per %d minute(s)", controller.Options.MaxDownloadsPerWindow, controller.Options.DownloadWindowMinutes),
			}
			select {
			case client.Send <- msg:
			default:
			}
			return nil
		}
	}

	msg := &Message{Command: MessageCommandCall, Payload: call, Flag: message.Flag}
	select {
	case client.Send <- msg:
	default:
	}
	return nil
}

func (controller *Controller) ProcessMessageCommandListCall(client *Client, message *Message) error {
	switch v := message.Payload.(type) {
	case map[string]any:
		searchOptions := NewCallSearchOptions().fromMap(v)
		if searchResults, err := controller.Calls.Search(searchOptions, client); err == nil {
			msg := &Message{Command: MessageCommandListCall, Payload: searchResults}
			select {
			case client.Send <- msg:
			default:
			}
		} else {
			return fmt.Errorf("controller.processmessage.commandlistcall: %v", err)
		}
	}
	return nil
}

func (controller *Controller) ProcessMessageCommandLivefeedMap(client *Client, message *Message) {
	// Check if this is a livefeed stop (null/empty map)
	wasAllOff := client.Livefeed.IsAllOff()

	client.Livefeed.FromMap(message.Payload)
	// Drop unauthorized / out-of-scope channels so stale LFM keys cannot play
	// traffic for systems/talkgroups outside the user's group plan.
	if client.SystemsMap != nil {
		client.Livefeed.ScrubToScopedSystems(client.SystemsMap)
	}
	msg := &Message{Command: MessageCommandLivefeedMap, Payload: !client.Livefeed.IsAllOff()}
	select {
	case client.Send <- msg:
	default:
	}

	// Only send available calls on initial livefeed start (not on channel toggles)
	// GitHub issue #93: Prevents backlog duplication when toggling channels
	if !client.Livefeed.IsAllOff() {
		// If livefeed was previously all off (initial start or resuming from stopped state)
		if wasAllOff {
			// Mark that we're starting fresh - backlog should be sent
			client.BacklogSent = false
		}

		// Only send backlog if we haven't sent it yet for this livefeed session
		if !client.BacklogSent {
			client.BacklogSent = true
			go controller.sendAvailableCallsToClient(client)
		}
	} else {
		// Livefeed turned off - reset flag so backlog will be sent on next start
		client.BacklogSent = false
	}
}

// sendAvailableCallsToClient sends calls that are currently available to a newly connected client
func (controller *Controller) sendAvailableCallsToClient(client *Client) {
	if client.User == nil && controller.scopeRestricted(client) && !controller.anonymousAllowed(client.ListenLink) {
		return
	}
	if !controller.clientHasFeature(client, "liveFeed") {
		return
	}

	// Calculate cutoff time based on user's default delay
	// If user has 5 min delay, and current time is 11:00 PM, get calls from 10:55 PM onwards
	defaultDelay := controller.Options.DefaultSystemDelay
	if client.User != nil {
		// Get user's default delay (group or user level)
		if client.User.UserGroupId > 0 {
			group := controller.UserGroups.Get(client.User.UserGroupId)
			if group != nil && group.Delay > 0 {
				defaultDelay = uint(group.Delay)
			}
		}
		if defaultDelay == controller.Options.DefaultSystemDelay && client.User.Delay > 0 {
			defaultDelay = uint(client.User.Delay)
		}
	}

	// Get backlog setting from user preferences (available to all users)
	var backlogMinutes uint = 0
	if client.User != nil && client.User.Settings != "" {
		var settings map[string]any
		if err := json.Unmarshal([]byte(client.User.Settings), &settings); err == nil {
			if backlog, ok := settings["livefeedBacklogMinutes"].(float64); ok {
				backlogMinutes = uint(backlog)
			}
		}
	}

	var cutoffTime time.Time
	if defaultDelay == 0 {
		// No delay - if backlog is requested, use it; otherwise return early
		if backlogMinutes == 0 {
			// No backlog requested - return early, only send new calls going forward
			return
		}
		// User requested backlog - use it as cutoff time from current time
		cutoffTime = time.Now().Add(-time.Duration(backlogMinutes) * time.Minute)
	} else {
		// User has a delay - backlog is measured from the start of the delay period
		// Example: 5 min delay, 2 min backlog, current time 11:00 PM
		// Delay period starts at 10:55 PM, backlog goes back 2 min from there = 10:53 PM
		// System/talkgroup delays are always respected and can't be overridden
		delayStartTime := time.Now().Add(-time.Duration(defaultDelay) * time.Minute)

		if backlogMinutes > 0 {
			// Subtract backlog from the delay start time
			cutoffTime = delayStartTime.Add(-time.Duration(backlogMinutes) * time.Minute)
		} else {
			// No backlog setting - start from delay period start only
			cutoffTime = delayStartTime
		}
	}

	var (
		rows *sql.Rows
		err  error
	)

	query := `SELECT c."callId", c."timestamp" FROM "calls" AS c WHERE c."timestamp" >= $1 ORDER BY c."timestamp" ASC LIMIT 1000`

	if rows, err = controller.Database.Sql.Query(query, cutoffTime.UnixMilli()); err != nil {
		controller.Logs.LogEvent(LogLevelError, fmt.Sprintf("sendAvailableCallsToClient query failed: %v", err))
		return
	}
	defer rows.Close()

	// Collect all IDs then fetch them in 3 bulk queries instead of N×2 individual
	// GetCall round-trips (1 transaction + 2 queries each = up to 3000 DB ops saved
	// for a full 1000-call backlog).
	var ids []uint64
	for rows.Next() {
		var id uint64
		var ts int64
		if err = rows.Scan(&id, &ts); err == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()

	backlogCalls := controller.Calls.GetCallsBulk(ids)

	for _, call := range backlogCalls {
		presented := controller.prepareCallEmit(call, client)
		if presented == nil {
			continue
		}

		// For delayed feed catchup: send all calls from the delayed window
		// The cutoff time was already calculated based on user's delay
		// So all calls in the query result should be sent (no additional delay checks)
		msg := &Message{Command: MessageCommandCall, Payload: presented}
		// Use non-blocking send for safety, with small delay to preserve order
		select {
		case client.Send <- msg:
			// Small delay to ensure chronological order is preserved
			time.Sleep(1 * time.Millisecond)
		default:
			// Channel full or client disconnected, skip to avoid blocking
		}
	}
}

func (controller *Controller) requiresUserAuth() bool {
	if controller.Options == nil {
		return false
	}
	return controller.Options.RequireListenerSignIn
}

func (controller *Controller) ProcessMessageCommandPin(client *Client, message *Message) error {
	const maxAuthCount = 5

	switch v := message.Payload.(type) {
	case string:
		b, err := base64.StdEncoding.DecodeString(v)
		if err != nil {
			return fmt.Errorf("controller.processmessage.commandpin: %v", err)
		}

		client.AuthCount++
		if client.AuthCount > maxAuthCount {
			msg := &Message{Command: MessageCommandPin}
			select {
			case client.Send <- msg:
			default:
			}
			return nil
		}

		code := string(b)
		user := controller.Users.GetUserByPin(code)

		// If user auth is required and no user found, reject
		if controller.requiresUserAuth() && user == nil {
			controller.noteListenerBadPin(client)
			controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("invalid user pin for ip %s", client.GetRemoteAddr()))
			msg := &Message{Command: MessageCommandPin}
			select {
			case client.Send <- msg:
			default:
			}
			return nil
		}

		// Suspended accounts cannot authenticate at all (unlike expired PIN, which can still see pricing)
		if user != nil && user.IsSuspended() {
			controller.noteListenerSignedIn(client, user, "suspended")
			controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("suspended user pin auth denied for %s from %s", user.Email, client.GetRemoteAddr()))
			msg := &Message{Command: MessageCommandError, Payload: "Account suspended"}
			select {
			case client.Send <- msg:
			default:
			}
			return nil
		}

		// Check if PIN is expired - we still want to send config so user can see pricing options
		var pinExpired bool
		if user != nil {
			pinExpired = user.PinExpired()
			client.PinExpired = pinExpired
			if pinExpired {
				controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("expired pin for user %s", user.Email))
				msg := &Message{Command: MessageCommandExpired}
				select {
				case client.Send <- msg:
				default:
				}
				// Continue to set user and send config so they can see pricing options and subscribe
			}
		} else {
			client.PinExpired = false
		}

		// Serialize authentication per user to prevent race conditions
		if user != nil {
			// Check if this client is already authenticated
			if client.User != nil && client.User.Id == user.Id {
				log.Printf("DEBUG: Client from IP %s already authenticated as user %s, ignoring duplicate auth",
					client.GetRemoteAddr(), user.Email)
				return nil
			}

			// Get or create mutex for this user
			controller.authMutexesMutex.Lock()
			userMutex, exists := controller.authMutexes[user.Id]
			if !exists {
				userMutex = &sync.Mutex{}
				controller.authMutexes[user.Id] = userMutex
			}
			controller.authMutexesMutex.Unlock()

			// Lock this user's authentication mutex
			userMutex.Lock()
			defer userMutex.Unlock()

			effectiveLimit := controller.userEffectiveConnectionLimit(user)
			if effectiveLimit > 0 {
				currentCount := controller.Clients.UserConnectionCount(user)
				if currentCount >= effectiveLimit {
					evicted := controller.Clients.EvictOldestUserConnections(user, effectiveLimit-1)
					controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("connection limit %d reached for user %s, disconnected %d oldest connection(s)", effectiveLimit, user.Email, len(evicted)))
					for _, old := range evicted {
						// Tell a still-live device why it was dropped (its app shows the
						// limit screen instead of reconnecting), then close it.
						select {
						case old.Send <- &Message{Command: MessageCommandMax, Payload: effectiveLimit}:
						default:
						}
						if conn := old.Conn; conn != nil {
							time.AfterFunc(2*time.Second, func() { conn.Close() })
						}
					}
				}
			}

			// Set user and authenticate (still holding the lock)
			client.AuthCount = 0
			client.User = user
		} else {
			client.AuthCount = 0
			client.User = user
		}

		if user != nil {
			authNote := "pin"
			if pinExpired {
				authNote = "expired-pin"
			}
			controller.noteListenerSignedIn(client, user, authNote)
			if !pinExpired {
				if err := controller.Users.RecordLastLogin(user, controller.Database); err != nil {
					controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to record last login for user %s: %v", user.Email, err))
				}
			} else {
				controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("user connected with expired pin email=%s ip=%s (sending config for subscription)", user.Email, client.GetRemoteAddr()))
			}
			if strings.TrimSpace(user.Pin) != "" {
				msg := &Message{Command: MessageCommandPinSet, Payload: user.Pin}
				select {
				case client.Send <- msg:
				default:
				}
			}
		}

		client.SendConfig(controller.Groups, controller.Options, controller.Systems, controller.Tags)

		// Attempt to restore buffered calls from a previous disconnection
		if user != nil && !pinExpired && controller.ReconnectionMgr != nil {
			controller.ReconnectionMgr.RestoreClientState(client)
		}
	}

	return nil
}

func (controller *Controller) ProcessMessageCommandVersion(client *Client) {
	p := map[string]string{"version": Version}

	if len(controller.Options.Branding) > 0 {
		p["branding"] = controller.Options.Branding
	}

	if len(controller.Options.Email) > 0 {
		p["email"] = controller.Options.Email
	}

	msg := &Message{Command: MessageCommandVersion, Payload: p}
	select {
	case client.Send <- msg:
	default:
	}
}

func (controller *Controller) Start() error {
	var err error

	if controller.running {
		return errors.New("controller already running")
	} else {
		controller.running = true
	}

	controller.Logs.LogEvent(LogLevelWarn, "server started")

	if len(controller.Config.BaseDir) > 0 {
		log.Printf("base folder is %s\n", controller.Config.BaseDir)
	}

	startupStart := time.Now()

	// Clear any pending tones and waiting short calls from previous session
	controller.clearPendingState()

	// Reset any calls stuck in "processing" status from previous session
	controller.resetStuckTranscriptions()

	// Batch database reads for better performance
	dbReadStart := time.Now()
	log.Printf("startup: loading configuration from database...")
	if err = controller.readAllData(); err != nil {
		return err
	}
	log.Printf("startup: database load completed in %s", time.Since(dbReadStart).Round(time.Millisecond))
	controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("startup: database load completed in %s", time.Since(dbReadStart).Round(time.Millisecond)))

	controller.markStartupReady(startupStart)

	controller.Users.SetRelayListenerEmailSyncCallbacks(
		controller.relayListenerUserUpserted,
		controller.relayListenerUserRemoved,
		controller.relayListenerUserEmailChanged,
	)
	go controller.maybeBootstrapRelayListenerEmails()

	// Fetch Radio Reference API key from relay server if not already stored.
	// Run in background — the server does not need this key to start accepting calls.
	if controller.Options.RadioReferenceAPIKey == "" {
		go controller.fetchRadioReferenceAPIKey()
	}

	// Fetch the AES-256-GCM audio encryption key and the client token from the relay
	// server if encryption is enabled. Both are held in memory only — never in the DB.
	if controller.Options.AudioEncryptionEnabled {
		if controller.Options.RelayServerAPIKey == "" {
			controller.Logs.LogEvent(LogLevelWarn, "audio encryption enabled but relay server API key not configured — encryption disabled")
		} else {
			go func() {
				// Fetch the master AES key (via ECDH — raw key never transmitted).
				key, err := FetchAudioKeyFromRelay(getRelayServerURL(), controller.Options.RelayServerAPIKey)
				if err != nil {
					controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("audio encryption: failed to fetch key from relay: %v — audio will be sent unencrypted", err))
					return
				}
				controller.AudioKey = key
				controller.Logs.LogEvent(LogLevelInfo, "audio encryption: AES-256-GCM key loaded from relay server")

				// Fetch the client token so it can be distributed to web/mobile clients.
				controller.fetchAudioClientToken()
			}()
		}
	}

	// Poll relay for full-suspension state (and receive updates via webhook when relay changes it).
	if controller.Options.RelayServerAPIKey != "" {
		go controller.startRelaySuspensionPoller()
		// Relay account sign-in refresh + Nominatim subscription status poll.
		// Safe to start even with no account yet — refresh is a no-op without
		// a stored refresh token, and the status poll works off the API key alone.
		go controller.startRelayAccountRefreshLoop()
	}

	// Initialize transcription queue after options are loaded
	if controller.Options.TranscriptionConfig.Enabled {
		controller.TranscriptionQueue = NewTranscriptionQueue(controller, controller.Options.TranscriptionConfig)
	} else {
		controller.Logs.LogEvent(LogLevelInfo, "transcription is disabled in config")
	}

	// Build the transcript parser from saved config (no-op if config is empty)
	controller.rebuildTranscriptParser()

	// Initialize Hydra transcription retrieval queue if enabled
	if controller.Options.HydraTranscriptionEnabled && controller.Options.HydraAPIKey != "" {
		controller.HydraTranscriptionRetrievalQueue = NewHydraTranscriptionRetrievalQueue(controller)
		controller.Logs.LogEvent(LogLevelInfo, "Hydra transcription retrieval queue started")
	}

	// Start system health monitoring for system admins
	controller.StartSystemHealthMonitoring()

	// Start reconnection manager cleanup routine
	if controller.ReconnectionMgr != nil {
		controller.ReconnectionMgr.StartCleanup()
		controller.Logs.LogEvent(LogLevelInfo, "Reconnection manager started")
	}

	// Start central management service if enabled
	if controller.Options.CentralManagementEnabled {
		controller.CentralManagement.Start()
		controller.Logs.LogEvent(LogLevelInfo, "Central Management service started")
	}

	// Start auto-updater (no-op if auto_update = false in ini)
	controller.Updater.Start()

	// Purge any duplicate rows saved before duplicates were dropped at ingest.
	// Runs once in the background at startup; deletes in small batches to avoid locking.
	go controller.purgeLegacyDuplicates()

	// Weekly Radio Reference comparison for linked systems; admins apply changes.
	go controller.startRadioReferenceUpdateLoop()

	// Create a context for graceful shutdown
	ctx, cancel := context.WithCancel(context.Background())
	controller.workerCancel = cancel

	// Start call workers before any optional restore work so ingest and clients
	// are not blocked behind delayed-call replay or maintenance tasks.
	workerCount := runtime.NumCPU() * 2
	controller.workerStats.activeWorkers = workerCount
	log.Printf("startup: starting %d call processing workers", workerCount)
	controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("Starting %d call processing workers", workerCount))

	for i := 0; i < workerCount; i++ {
		controller.workersWg.Add(1)
		go func(workerId int) {
			defer controller.workersWg.Done()
			defer func() {
				if r := recover(); r != nil {
					controller.Logs.LogEvent(LogLevelError, fmt.Sprintf("PANIC in Worker %d: %v", workerId, r))
				}
			}()

			for {
				select {
				case call := <-controller.Ingest:
					if call != nil {
						startTime := time.Now()
						controller.IngestCall(call)
						processTime := time.Since(startTime)

						controller.workerStats.Lock()
						controller.workerStats.totalCalls++
						if controller.workerStats.totalCalls == 1 {
							controller.workerStats.avgProcessTime = processTime
						} else {
							controller.workerStats.avgProcessTime = (controller.workerStats.avgProcessTime + processTime) / 2
						}
						controller.workerStats.Unlock()
						controller.RecentCalls.Bump()
					}
				case <-ctx.Done():
					return
				}
			}
		}(i)
	}

	log.Printf("startup: worker pool ready")
	controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("Worker pool started - %d workers ready", workerCount))

	// Start client management goroutine
	go func() {
		var timer *time.Timer

		emitClientsCount := func() {
			if timer == nil {
				timer = time.AfterFunc(time.Duration(5)*time.Second, func() {
					timer = nil
					controller.LogClientsCount()
					if controller.Options.ShowListenersCount {
						controller.Clients.EmitListenersCount()
					}
					timer = nil
				})
			}
		}

		for {
			select {
			case client := <-controller.Register:
				controller.Clients.Add(client)
				emitClientsCount()

			case client := <-controller.Unregister:
				controller.Clients.Remove(client)
				emitClientsCount()

			case <-ctx.Done():
				if timer != nil {
					timer.Stop()
				}
				return
			}
		}
	}()

	controller.Dirwatches.Start(controller)

	if err = controller.Admin.Start(); err != nil {
		return err
	}
	if err := controller.Delayer.Start(); err != nil {
		return err
	}
	if err := controller.Scheduler.Start(); err != nil {
		return err
	}

	readyIn := time.Since(startupStart).Round(time.Millisecond)
	log.Printf("startup: all services started in %s", readyIn)
	controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("startup: all services started in %s", readyIn))

	return nil
}

func (controller *Controller) markStartupReady(startupStart time.Time) {
	if !controller.startupReady.CompareAndSwap(false, true) {
		return
	}
	controller.startupReadyAt.Store(time.Now().UnixNano())
	readyIn := time.Since(startupStart).Round(time.Millisecond)
	log.Printf("startup: config loaded, accepting connections in %s", readyIn)
	controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("startup: config loaded, accepting connections in %s", readyIn))
}

// IsStartupReady reports whether configuration finished loading from the database.
func (controller *Controller) IsStartupReady() bool {
	if controller == nil {
		return false
	}
	return controller.startupReady.Load()
}

// StartupReadyAt is when markStartupReady ran, or zero if not ready yet.
func (controller *Controller) StartupReadyAt() time.Time {
	if controller == nil {
		return time.Time{}
	}
	ns := controller.startupReadyAt.Load()
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, ns)
}

// rebuildTranscriptParser compiles a new TranscriptParser from the current
// Options.TranscriptParserConfig and stores it as the active parser.
func (controller *Controller) rebuildTranscriptParser() {
	p := NewTranscriptParser(controller.Options.TranscriptParserConfig)
	activeTranscriptParser.Store(p)
}

// RestartTranscriptionQueue restarts the transcription queue with updated settings
func (controller *Controller) RestartTranscriptionQueue() {
	controller.transcriptionQueueMu.Lock()
	defer controller.transcriptionQueueMu.Unlock()

	// Stop existing queue if it exists
	if controller.TranscriptionQueue != nil {
		controller.Logs.LogEvent(LogLevelInfo, "stopping existing transcription queue for configuration update")
		controller.TranscriptionQueue.Stop()
		controller.TranscriptionQueue = nil
	}

	// Start new queue if transcription is enabled
	if controller.Options.TranscriptionConfig.Enabled {
		controller.Logs.LogEvent(LogLevelInfo, "starting transcription queue with updated configuration")
		controller.TranscriptionQueue = NewTranscriptionQueue(controller, controller.Options.TranscriptionConfig)
	} else {
		controller.Logs.LogEvent(LogLevelInfo, "transcription is disabled in config")
	}
}

// ApplyOptionsRuntimeSideEffects applies in-memory runtime updates after a partial
// options save (PATCH /api/admin/options). Keeps all provider credentials in the
// database; only rebinds the active transcription queue to the selected provider.
func (controller *Controller) ApplyOptionsRuntimeSideEffects(partial map[string]any) {
	if OptionsPatchTouchesTranscriptionWithCurrent(partial, controller.Options) {
		controller.RestartTranscriptionQueue()
	}
	if _, ok := partial["transcriptParserConfig"]; ok {
		controller.rebuildTranscriptParser()
	}
	if OptionsPatchTouchesNoAudioMonitoring(partial) {
		go controller.StartNoAudioMonitoringForAllSystems()
		go controller.StartNoAudioMonitoringForAllApiKeys()
	}
	if controller.DedupCache != nil {
		if _, ok := partial["duplicateDetectionTimeFrame"]; ok {
			controller.DedupCache.UpdateTTL(controller.Options.DuplicateDetectionTimeFrame)
		}
		if _, ok := partial["duplicateTimestampWindow"]; ok {
			controller.DedupCache.UpdateMatchWindow(controller.Options.DuplicateTimestampWindow)
		}
	}
}

// readAllData reads all data from the database in a single function for better organization
func (controller *Controller) readAllData() error {
	// Read all data in parallel for better performance
	var wg sync.WaitGroup
	errChan := make(chan error, 10)

	readFunc := func(fn func() error, name string) {
		defer wg.Done()
		t := time.Now()
		if err := fn(); err != nil {
			errChan <- fmt.Errorf("failed to read %s: %v", name, err)
			return
		}
		elapsed := time.Since(t)
		if elapsed > 500*time.Millisecond {
			controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("startup: loaded %s in %s", name, elapsed.Round(time.Millisecond)))
		}
	}

	wg.Add(21)
	go readFunc(func() error { return controller.Apikeys.Read(controller.Database) }, "apikeys")
	go readFunc(func() error { return controller.Dirwatches.Read(controller.Database) }, "dirwatches")
	go readFunc(func() error { return controller.Downstreams.Read(controller.Database) }, "downstreams")
	go readFunc(func() error { return controller.Groups.Read(controller.Database) }, "groups")
	go readFunc(func() error { return controller.Options.Read(controller.Database) }, "options")
	go readFunc(func() error {
		return controller.Systems.Read(controller.Database)
	}, "systems")
	go readFunc(func() error { return controller.Tags.Read(controller.Database) }, "tags")
	go readFunc(func() error { return controller.Users.Read(controller.Database) }, "users")
	go readFunc(func() error { return controller.UserGroups.Load(controller.Database) }, "userGroups")
	go readFunc(func() error { return controller.ListenLinks.Load(controller.Database) }, "listenLinks")
	go readFunc(func() error { return controller.RegistrationCodes.Load(controller.Database) }, "registrationCodes")
	go readFunc(func() error { return controller.TransferRequests.Load(controller.Database) }, "transferRequests")
	go readFunc(func() error { return controller.DeviceTokens.Load(controller.Database) }, "deviceTokens")
	go readFunc(func() error { return controller.DelayModeration.Read(controller.Database) }, "delayModerators")
	go readFunc(func() error { return controller.AdminRoles.Read(controller.Database) }, "adminRoles")
	go readFunc(func() error { return controller.SocialPosting.Read() }, "socialDestinations")

	// Load performance caches
	go readFunc(func() error { return controller.PreferencesCache.Read(controller.Database) }, "preferencesCache")
	go readFunc(func() error { return controller.KeywordListsCache.Read(controller.Database) }, "keywordListsCache")
	go readFunc(func() error { return controller.CallNaturesCache.Read(controller.Database) }, "callNaturesCache")
	go readFunc(func() error { return controller.IdLookupsCache.Read(controller.Database) }, "idLookupsCache")
	go readFunc(func() error { return controller.RecentAlertsCache.Read(controller.Database) }, "recentAlertsCache")

	// Wait for all reads to complete
	wg.Wait()
	close(errChan)

	// Check for any errors
	for err := range errChan {
		if err != nil {
			return err
		}
	}

	// Check for duplicate emails and log them
	controller.checkDuplicateEmails()

	controller.migrateT911Connection()
	go controller.watchT911KeyRequest()

	// Issue #283: with auto-enable off (default), freeze All/"*" grants so newly
	// created systems/talkgroups are not silently included in existing groups.
	controller.freezeUserGroupWildcards()

	controller.pruneDeletedGroupMemberships()

	// Group calls mapped while incident grouping was off or the server was down.
	go controller.IncidentGroups.Backfill()

	// Post incidents to social destinations with auto-post on.
	go controller.SocialPosting.RunAuto()

	// Update reconnection manager settings from options
	if controller.ReconnectionMgr != nil {
		controller.ReconnectionMgr.HoldDuration = time.Duration(controller.Options.ReconnectionGracePeriod) * time.Second
		controller.ReconnectionMgr.MaxBufferSize = int(controller.Options.ReconnectionMaxBufferSize)
		controller.ReconnectionMgr.Enabled = true // Always enabled — not user-configurable
		log.Printf("[ReconnectionManager] Configured - Enabled: %v, Grace Period: %ds, Max Buffer: %d",
			controller.ReconnectionMgr.Enabled,
			controller.Options.ReconnectionGracePeriod,
			controller.Options.ReconnectionMaxBufferSize)
	}

	// Align in-memory duplicate cache with persisted arrival-window / retention options.
	if controller.DedupCache != nil {
		controller.DedupCache.UpdateTTL(controller.Options.DuplicateDetectionTimeFrame)
		controller.DedupCache.UpdateMatchWindow(controller.Options.DuplicateTimestampWindow)
	}

	return nil
}

// freezeUserGroupWildcards expands talkgroups:"*" to explicit TG lists for
// usergroups with autoEnableNewTalkgroups=false. Does not rewrite empty All
// (that would incorrectly grant every existing system); admins freeze All by
// saving the group with the toggle off.
func (controller *Controller) freezeUserGroupWildcards() {
	if controller == nil || controller.UserGroups == nil || controller.Systems == nil || controller.Database == nil {
		return
	}
	for _, group := range controller.UserGroups.GetAll() {
		if group == nil || group.AutoEnableNewTalkgroups {
			continue
		}
		before := group.SystemAccess
		group.ExpandStarTalkgroups(controller.Systems)
		if group.SystemAccess == before {
			continue
		}
		if err := controller.UserGroups.Update(group, controller.Database); err != nil {
			log.Printf("freezeUserGroupWildcards: failed to update group %d (%s): %v", group.Id, group.Name, err)
			continue
		}
		controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf(
			"usergroup %d (%s): expanded talkgroup wildcards so new talkgroups are not auto-granted",
			group.Id, group.Name,
		))
	}
}

// pruneDeletedGroupMemberships removes groups that no longer exist from every
// user's memberships, so a deleted group can't linger as a membership that
// matches nothing.
func (controller *Controller) pruneDeletedGroupMemberships() {
	if controller == nil || controller.Users == nil || controller.UserGroups == nil || controller.Database == nil {
		return
	}
	changed := 0
	for _, user := range controller.Users.GetAllUsers() {
		if user == nil {
			continue
		}
		ids := user.GroupIds()
		kept := make([]uint64, 0, len(ids))
		for _, id := range ids {
			if controller.UserGroups.Get(id) != nil {
				kept = append(kept, id)
			}
		}
		if len(kept) == len(ids) {
			continue
		}
		oldPrimary := user.UserGroupId
		if controller.UserGroups.Get(user.UserGroupId) == nil {
			user.UserGroupId = 0
		}
		user.SetGroupIds(kept)
		if user.UserGroupId != oldPrimary {
			user.IsGroupAdmin = false
		}
		controller.Users.Update(user)
		changed++
	}
	if changed == 0 {
		return
	}
	if err := controller.Users.Write(controller.Database); err != nil {
		log.Printf("pruneDeletedGroupMemberships: failed to write users: %v", err)
		return
	}
	controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("removed deleted user groups from %d users' memberships", changed))
}

// userGroups resolves all of a user's group memberships to live *UserGroup.
func (controller *Controller) userGroups(user *User) []*UserGroup {
	if user == nil {
		return nil
	}
	ids := user.GroupIds()
	groups := make([]*UserGroup, 0, len(ids))
	for _, id := range ids {
		if g := controller.UserGroups.Get(id); g != nil {
			groups = append(groups, g)
		}
	}
	return groups
}

// groupsGrantAccess reports whether ANY of the user's groups grants access to
// the system (and talkgroup when present). With multiple memberships a user's
// access is the UNION of their groups. Returns true when there is no group
// ceiling to apply.
func (controller *Controller) groupsGrantAccess(user *User, systemRef uint, talkgroup *Talkgroup) bool {
	groups := controller.userGroups(user)
	if len(groups) == 0 {
		return true
	}
	for _, group := range groups {
		if !group.HasSystemAccess(uint64(systemRef)) {
			continue
		}
		if talkgroup != nil && !group.HasTalkgroupAccess(uint64(systemRef), talkgroup.TalkgroupRef) {
			continue
		}
		return true
	}
	return false
}

func (controller *Controller) userHasAccess(user *User, call *Call) bool {
	if user == nil || call == nil || call.System == nil {
		return true
	}

	// Group access is a ceiling: any group granting the system+talkgroup is enough.
	if !controller.groupsGrantAccess(user, call.System.SystemRef, call.Talkgroup) {
		return false
	}

	// Check user-level access (can further restrict access beyond the groups)
	return user.HasAccess(call)
}

func (controller *Controller) userEligibleForTalkgroupAlert(userId uint64, call *Call) bool {
	if call == nil || call.System == nil || call.Talkgroup == nil {
		return false
	}
	user := controller.Users.GetUserById(userId)
	if user == nil {
		return false
	}
	return controller.userHasAccess(user, call)
}

func (controller *Controller) userHasSystemScopeAccess(user *User, systemRef uint) bool {
	if user == nil || systemRef == 0 {
		return false
	}
	groups := controller.userGroups(user)
	if len(groups) > 0 {
		granted := false
		for _, group := range groups {
			if group.HasSystemAccess(uint64(systemRef)) {
				granted = true
				break
			}
		}
		if !granted {
			return false
		}
	}
	return user.HasSystemScopeAccess(systemRef)
}

func (controller *Controller) userHasTalkgroupScopeAccess(user *User, systemRef uint, talkgroupRef uint) bool {
	if user == nil || systemRef == 0 || talkgroupRef == 0 {
		return false
	}
	call := &Call{
		System:    &System{SystemRef: systemRef},
		Talkgroup: &Talkgroup{TalkgroupRef: talkgroupRef},
	}
	return controller.userHasAccess(user, call)
}

func (controller *Controller) userCanViewSystemAlerts(user *User) bool {
	if user == nil {
		return false
	}
	if user.SystemAdmin {
		return true
	}
	return user.HasAnySystemNoAudioAlertScope() || user.HasAnyApiKeyNoAudioAlertScope()
}

// Helper method to get effective delay for a user (uses group settings if available)
func (controller *Controller) userEffectiveDelay(user *User, call *Call, defaultDelay uint) uint {
	if user == nil || call == nil || call.System == nil || call.Talkgroup == nil {
		return defaultDelay
	}

	// Across the groups that actually grant access to this call, use the most
	// permissive (minimum) configured group delay. Fall back to the user's own
	// delay when no group configures one.
	//
	// A granting group with no delay configured counts as defaultDelay (live
	// when the server default is 0). Previously such groups were skipped, so a
	// user in a live paid tier plus a delayed free tier covering the same
	// system got the free tier's delay on calls they were paying to hear live.
	best := defaultDelay
	granting := false
	configured := false
	for _, group := range controller.userGroups(user) {
		if !group.HasSystemAccess(uint64(call.System.SystemRef)) ||
			!group.HasTalkgroupAccess(uint64(call.System.SystemRef), call.Talkgroup.TalkgroupRef) {
			continue
		}
		groupDelay := group.EffectiveDelay(call, defaultDelay)
		if groupDelay != defaultDelay || group.Delay > 0 || len(group.systemDelaysMap) > 0 || len(group.talkgroupDelaysMap) > 0 {
			configured = true
		}
		if !granting || groupDelay < best {
			best = groupDelay
			granting = true
		}
	}
	if configured {
		return best
	}

	// Fall back to user-level delays
	return user.EffectiveDelay(call, defaultDelay)
}

// Helper method to get effective connection limit for a user (uses group settings if available)
func (controller *Controller) userEffectiveConnectionLimit(user *User) uint {
	if user == nil {
		return 0
	}

	// Across a user's groups, take the most generous (maximum) group connection
	// limit; fall back to the user's own limit when no group sets one.
	best := uint(0)
	for _, group := range controller.userGroups(user) {
		if group.ConnectionLimit > best {
			best = group.ConnectionLimit
		}
	}
	if best > 0 {
		return best
	}

	// Fall back to user-level connection limit
	return user.ConnectionLimit
}

func (controller *Controller) fetchRadioReferenceAPIKey() {
	relayServerURL := getRelayServerURL()

	// Get auth key using the same method as relay server
	authKey := getRelayServerAuthKey()

	// Fetch API key from relay server
	url := fmt.Sprintf("%s/api/radio-reference-api-key", relayServerURL)
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to create request for Radio Reference API key: %v", err))
		return
	}

	req.Header.Set("X-Rdio-Auth", authKey)

	client := &http.Client{
		Timeout: 10 * time.Second,
	}

	resp, err := client.Do(req)
	if err != nil {
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to fetch Radio Reference API key from relay server: %v", err))
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("relay server returned error %d when fetching Radio Reference API key: %s", resp.StatusCode, string(body)))
		return
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to decode Radio Reference API key response: %v", err))
		return
	}

	if apiKey, ok := result["api_key"].(string); ok && apiKey != "" {
		controller.Options.RadioReferenceAPIKey = apiKey
		if err := controller.Options.Write(controller.Database); err != nil {
			controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to save Radio Reference API key to database: %v", err))
			return
		}
	} else {
		controller.Logs.LogEvent(LogLevelWarn, "Radio Reference API key not found in relay server response")
	}
}

// fetchAudioClientToken retrieves the audio_client_token from the relay server
// using the TLR server's registered push-notification API key. The token is stored
// in memory on the Controller and included in config messages sent to web/mobile
// clients so they can perform their own ECDH key exchange with the relay server.
func (controller *Controller) fetchAudioClientToken() {
	apiKey := controller.Options.RelayServerAPIKey
	if apiKey == "" {
		controller.Logs.LogEvent(LogLevelWarn, "audio encryption: relay server API key not set — cannot fetch client token")
		return
	}

	url := fmt.Sprintf("%s/api/audio/client-token", getRelayServerURL())
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("audio encryption: failed to build client-token request: %v", err))
		return
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("audio encryption: failed to fetch client token from relay: %v", err))
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("audio encryption: relay returned %d fetching client token: %s", resp.StatusCode, string(body)))
		return
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("audio encryption: failed to decode client token response: %v", err))
		return
	}

	if token, ok := result["client_token"].(string); ok && token != "" {
		controller.AudioClientToken = token
		controller.Logs.LogEvent(LogLevelInfo, "audio encryption: client token loaded from relay server")

		// Push a fresh config to all currently connected clients so they receive
		// the token immediately (they may have connected before the async fetch
		// completed and received an empty token in their initial config).
		controller.Clients.EmitConfig(controller)
	} else {
		controller.Logs.LogEvent(LogLevelWarn, "audio encryption: client token not found in relay response — is audio_client_token set in relay-server.ini?")
	}
}

// SyncConfigToFile syncs the current configuration to a file if config sync is enabled
// This is used for Google Drive sync and other file-based sync solutions
func (controller *Controller) SyncConfigToFile() {
	// Central Management keeps its own versioned copy of the config. This runs
	// after every config change, independent of the file sync settings below.
	if controller.CentralManagement != nil {
		controller.CentralManagement.NotifyConfigChanged()
	}

	if !controller.Options.ConfigSyncEnabled {
		return
	}
	if controller.Options.ConfigSyncPath == "" {
		return
	}

	// Get current config (this matches the format expected by import)
	config := controller.Admin.GetConfig()

	// Marshal to JSON (same format as manual export)
	configJSON, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		log.Printf("Failed to marshal config for sync: %v", err)
		return
	}

	// Ensure directory exists
	syncPath := controller.Options.ConfigSyncPath
	if err := os.MkdirAll(syncPath, 0755); err != nil {
		log.Printf("Failed to create sync directory %s: %v", syncPath, err)
		return
	}

	baseName := sanitizeConfigSyncFileName(controller.Options.ConfigSyncFileName)
	fileName := filepath.Join(syncPath, baseName)
	tempFileName := fileName + ".tmp"

	// Write to temp file
	if err := os.WriteFile(tempFileName, configJSON, 0644); err != nil {
		log.Printf("Failed to write config to temp file %s: %v", tempFileName, err)
		return
	}

	// Atomic rename (overwrites existing file)
	if err := os.Rename(tempFileName, fileName); err != nil {
		log.Printf("Failed to rename temp file to %s: %v", fileName, err)
		// Clean up temp file on error
		os.Remove(tempFileName)
		return
	}

	log.Printf("Config synced to %s", fileName)
}

func (controller *Controller) Terminate() {
	// Cancel worker context to signal workers to stop
	if controller.workerCancel != nil {
		controller.workerCancel()
		log.Println("Worker context cancelled, waiting for workers to finish...")

		// Wait for workers to finish with a timeout
		done := make(chan struct{})
		go func() {
			controller.workersWg.Wait()
			close(done)
		}()

		select {
		case <-done:
			log.Println("All workers finished gracefully")
		case <-time.After(10 * time.Second):
			log.Println("Worker shutdown timeout reached (10s), proceeding with shutdown")
		}
	}

	// Stop scheduler
	if controller.Scheduler != nil {
		controller.Scheduler.Stop()
	}

	// Stop system health monitoring ticker
	if controller.healthMonitorStop != nil {
		close(controller.healthMonitorStop)
	}
	if controller.sdrtrunkHealthStop != nil {
		close(controller.sdrtrunkHealthStop)
	}

	// Stop all per-system no-audio monitoring goroutines
	controller.noAudioMonitorStopsMu.Lock()
	for _, ch := range controller.noAudioMonitorStops {
		close(ch)
	}
	controller.noAudioMonitorStops = nil
	controller.noAudioMonitorStopsMu.Unlock()

	// Stop all per-API-key no-audio monitoring goroutines
	controller.apikeyNoAudioMonitorStopsMu.Lock()
	for _, ch := range controller.apikeyNoAudioMonitorStops {
		close(ch)
	}
	controller.apikeyNoAudioMonitorStops = nil
	controller.apikeyNoAudioMonitorStarted = nil
	controller.apikeyNoAudioMonitorStopsMu.Unlock()

	// Stop auto-updater background goroutine
	if controller.Updater != nil {
		controller.Updater.Stop()
	}

	controller.Dirwatches.Stop()

	// Stop dedup cache eviction goroutine
	if controller.DedupCache != nil {
		controller.DedupCache.Stop()
	}

	// Stop transcription queue
	if controller.TranscriptionQueue != nil {
		log.Println("Stopping transcription queue...")
		controller.TranscriptionQueue.Stop()
		log.Println("Transcription queue stopped")
	}

	// Close debug logger (give async audio saves a moment to finish)
	if controller.DebugLogger != nil {
		time.Sleep(500 * time.Millisecond) // Brief pause for pending audio writes
		controller.DebugLogger.Close()
		log.Println("Debug logger closed")
	}

	// Close transcription debug logger
	if controller.TranscriptionDebugLogger != nil {
		controller.TranscriptionDebugLogger.Close()
		log.Println("Transcription debug logger closed")
	}

	if err := controller.Database.Sql.Close(); err != nil {
		log.Println(err)
	}

	log.Println("Controller terminated gracefully")
}
