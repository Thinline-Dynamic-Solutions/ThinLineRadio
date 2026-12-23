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
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
)

type CallFrequency struct {
	Id        uint64
	CallId    uint64
	Dbm       int
	Errors    uint
	Frequency uint
	Offset    float32
	Spikes    uint
}

type CallMeta struct {
	SiteId          uint64
	SiteLabel       string
	SiteRef         string // Site ID as string to preserve leading zeros
	SystemId        uint64
	SystemLabel     string
	SystemRef       uint
	TalkgroupGroups []string
	TalkgroupId     uint64
	TalkgroupLabel  string
	TalkgroupName   string
	TalkgroupRef    uint
	TalkgroupTag    string
	UnitLabels      []string
	UnitRefs        []uint
}

type CallUnit struct {
	Id      uint64
	CallId  uint64
	Label   string // P25 talker alias or other unit label (dynamic, from call upload)
	Offset  float32
	UnitRef uint
}

type Call struct {
	Id                   uint64
	Audio                []byte
	AudioPath            string // where Audio is stored outside the database; empty = calls."audio"
	AudioFilename        string
	AudioMime            string
	OriginalAudio        []byte // Original audio before AAC conversion (used for transcription)
	OriginalAudioMime    string // Original audio MIME type
	Delayed              bool
	Frequencies          []CallFrequency
	Frequency            uint
	Meta                 CallMeta
	Patches              []uint
	SiteRef              string // Site ID as string to preserve leading zeros
	System               *System
	Talkgroup            *Talkgroup
	Timestamp            time.Time
	Units                []CallUnit
	ToneSequence         *ToneSequence
	HasTones             bool
	Transcript           string
	ReviewedTranscript   string
	TrainingReviewStatus string // pending, submitted
	TranscriptConfidence float64
	TranscriptionStatus  string
	AlertSummary         string // Optional short LLM summary for alerts (when summarized alerts enabled)
	// ExtractedAddress is an optional short scene address / place from Gemini
	// when incident-mapping address extraction is enabled. Runtime + DB column.
	ExtractedAddress string
	ApiKeyId         *uint64 // API key used for upload (for preferred API key logic)

	// Add back simple fields for compatibility with v6 uploads
	SystemId    uint `json:"system"`
	TalkgroupId uint `json:"talkgroup"`

	// RDIO/upstream transcription passthrough fields
	// Set by the uploader when transcription was already processed externally.
	// Empty when transcription is disabled or audio is outside 2s-250s range.
	TransmissionId string    // upstream transmission ID (e.g. from RDIO/AlertPage)
	RequestId      string    // upstream request correlation ID
	SignalJobId    string    // upstream signal job ID (e.g. 1772856910589-fd88c97f)
	ReceivedAt     time.Time // when TLR received this call

	// Cached audio duration in seconds. Computed once on first call to getCallDuration
	// and reused for all subsequent checks (duration check, tone-only check, etc.).
	// Not persisted to DB or included in JSON output.
	Duration float64

	IsDuplicate bool   `json:"isDuplicate,omitempty"`
	AudioHash   string `json:"audioHash,omitempty"`

	// IsForwarded is set when this call was received from another TLR server via
	// downstream forwarding. It is runtime-only (never stored in DB) and prevents
	// the receiving server from re-forwarding the call, breaking circular loops.
	IsForwarded bool `json:"-"`

	// CoreRecordingId is the SDRTrunk Thinline Radio Core recording id.
	// CoreAccepted is set once that recording has been stored.
	// CoreRejectReason says why it was not stored.
	// CoreFallback marks a held recording the site uploaded without being asked,
	// after losing its connection, so another site may already have delivered it.
	CoreRecordingId  string `json:"-"`
	CoreAccepted     bool   `json:"-"`
	CoreRejectReason string `json:"-"`
	CoreFallback     bool   `json:"-"`

	// ToneSourceTalkgroupId is runtime-only. When pending tones from one talkgroup
	// attach to a voice call on another (linked-voice), this is the DB id of the
	// talkgroup where tones were detected — used for alertCooldownSeconds lookup.
	ToneSourceTalkgroupId uint64 `json:"-"`
}

func NewCall() *Call {
	return &Call{
		Frequencies: []CallFrequency{},
		Frequency:   0,
		Meta: CallMeta{
			TalkgroupGroups: []string{},
			UnitLabels:      []string{},
			UnitRefs:        []uint{},
		},
		Patches:     []uint{},
		Units:       []CallUnit{},
		SystemId:    0,
		TalkgroupId: 0,
	}
}

func (call *Call) IsValid() (ok bool, err error) {
	ok = true

	if len(call.Audio) <= 44 {
		ok = false
		err = errors.New("no audio")
	}

	if call.Timestamp.UnixMilli() == 0 {
		ok = false
		err = errors.New("no timestamp")
	}

	if call.SystemId < 1 {
		ok = false
		err = errors.New("no system")
	}

	if call.TalkgroupId < 1 {
		ok = false
		err = errors.New("no talkgroup")
	}

	return ok, err
}

func (call *Call) MarshalJSON() ([]byte, error) {
	audio := strings.ReplaceAll(fmt.Sprintf("%v", call.Audio), " ", ",")

	callMap := map[string]any{
		"id": call.Id,
		"audio": map[string]any{
			"data": json.RawMessage(audio),
			"type": "Buffer",
		},
		"audioName": call.AudioFilename,
		"audioType": call.AudioMime,
		"dateTime":  call.Timestamp.Format(time.RFC3339),
		"delayed":   call.Delayed,
		"patches":   call.Patches,
		"hasTones":  call.HasTones,
	}

	if call.ToneSequence != nil {
		callMap["toneSequence"] = call.ToneSequence
	}

	if call.Transcript != "" {
		transcript := call.Transcript
		callMap["transcriptConfidence"] = call.TranscriptConfidence
		callMap["transcriptionStatus"] = call.TranscriptionStatus
		if p := activeTranscriptParser.Load(); p != nil {
			corrected, annotations := p.AnnotateTranscript(call.Transcript)
			transcript = corrected
			if len(annotations) > 0 {
				callMap["transcriptAnnotations"] = annotations
			}
		}
		callMap["transcript"] = transcript
	}
	if call.AlertSummary != "" {
		callMap["alertSummary"] = call.AlertSummary
	}

	if len(call.Frequencies) > 0 {
		freqs := []map[string]any{}
		for _, f := range call.Frequencies {
			freq := map[string]any{
				"errorCount": f.Errors,
				"freq":       f.Frequency,
				"pos":        f.Offset,
				"spikeCount": f.Spikes,
			}

			if f.Dbm > 0 {
				freq["dbm"] = f.Dbm
			}

			freqs = append(freqs, freq)
		}

		callMap["frequencies"] = freqs
	}

	if call.SiteRef != "" {
		callMap["site"] = call.SiteRef
	}

	if call.System != nil {
		callMap["system"] = call.System.SystemRef
	} else if call.SystemId > 0 {
		callMap["system"] = call.SystemId
	}

	if call.Talkgroup != nil {
		callMap["talkgroup"] = call.Talkgroup.TalkgroupRef
	} else if call.TalkgroupId > 0 {
		callMap["talkgroup"] = call.TalkgroupId
	}

	// Populate Units from Meta.UnitRefs if Units is empty (for JSON marshaling only)
	unitsToUse := call.Units
	if len(unitsToUse) == 0 && len(call.Meta.UnitRefs) > 0 {
		// Create temporary units from Meta.UnitRefs for marshaling
		unitsToUse = make([]CallUnit, 0, len(call.Meta.UnitRefs))
		for _, unitRef := range call.Meta.UnitRefs {
			// Include all unitRefs, even 0, to match v6 behavior
			unitsToUse = append(unitsToUse, CallUnit{
				UnitRef: unitRef,
				Offset:  0,
			})
		}
	}

	if len(unitsToUse) > 0 {
		sources := []map[string]any{}
		for _, unit := range unitsToUse {
			entry := map[string]any{
				"pos": unit.Offset,
				"src": unit.UnitRef,
			}
			if unit.Label != "" {
				entry["tag"] = unit.Label
			}
			sources = append(sources, entry)
		}
		callMap["sources"] = sources
		// Also set source field as fallback for frontend compatibility (v6 style)
		// Always set source from first unit, even if 0, to match v6 behavior
		callMap["source"] = unitsToUse[0].UnitRef
	} else {
		// If no units at all, set source to 0 to match v6 behavior where source is always present
		callMap["source"] = 0
	}

	if call.Frequency > 0 {
		callMap["frequency"] = call.Frequency
	}

	if call.Duration > 0 {
		callMap["duration"] = call.Duration
	}

	return json.Marshal(callMap)
}

func (call *Call) ToJson() (string, error) {
	if b, err := json.Marshal(call); err == nil {
		return string(b), nil
	} else {
		return "", fmt.Errorf("call.tojson: %v", err)
	}
}

// MarshalJSONWithEncryption serialises the call like MarshalJSON but replaces
// the raw audio bytes with AES-256-GCM ciphertext (nonce prepended, base64-
// encoded) and sets audioType to AudioEncryptedType so clients know to decrypt.
// If encryption fails the call is marshalled without encryption as a fallback
// so playback is never silently broken.
func (call *Call) MarshalJSONWithEncryption(key []byte) ([]byte, error) {
	if len(key) != 32 {
		return json.Marshal(call)
	}

	encryptedAudio, err := EncryptAudio(key, call.Audio)
	if err != nil {
		// Fallback to unencrypted on error — callers log this upstream.
		return json.Marshal(call)
	}

	callMap := map[string]any{
		"id": call.Id,
		"audio": map[string]any{
			"data": encryptedAudio,
			"type": "EncryptedBuffer",
		},
		"audioName": call.AudioFilename,
		"audioType": AudioEncryptedType,
		"dateTime":  call.Timestamp.Format(time.RFC3339),
		"delayed":   call.Delayed,
		"patches":   call.Patches,
		"hasTones":  call.HasTones,
	}

	if call.ToneSequence != nil {
		callMap["toneSequence"] = call.ToneSequence
	}
	if call.Transcript != "" {
		transcript := call.Transcript
		callMap["transcriptConfidence"] = call.TranscriptConfidence
		callMap["transcriptionStatus"] = call.TranscriptionStatus
		if p := activeTranscriptParser.Load(); p != nil {
			corrected, annotations := p.AnnotateTranscript(call.Transcript)
			transcript = corrected
			if len(annotations) > 0 {
				callMap["transcriptAnnotations"] = annotations
			}
		}
		callMap["transcript"] = transcript
	}
	if call.AlertSummary != "" {
		callMap["alertSummary"] = call.AlertSummary
	}
	if len(call.Frequencies) > 0 {
		freqs := []map[string]any{}
		for _, f := range call.Frequencies {
			freq := map[string]any{
				"errorCount": f.Errors,
				"freq":       f.Frequency,
				"pos":        f.Offset,
				"spikeCount": f.Spikes,
			}
			if f.Dbm > 0 {
				freq["dbm"] = f.Dbm
			}
			freqs = append(freqs, freq)
		}
		callMap["frequencies"] = freqs
	}
	if call.SiteRef != "" {
		callMap["site"] = call.SiteRef
	}
	if call.System != nil {
		callMap["system"] = call.System.SystemRef
	} else if call.SystemId > 0 {
		callMap["system"] = call.SystemId
	}
	if call.Talkgroup != nil {
		callMap["talkgroup"] = call.Talkgroup.TalkgroupRef
	} else if call.TalkgroupId > 0 {
		callMap["talkgroup"] = call.TalkgroupId
	}

	unitsToUse := call.Units
	if len(unitsToUse) == 0 && len(call.Meta.UnitRefs) > 0 {
		unitsToUse = make([]CallUnit, 0, len(call.Meta.UnitRefs))
		for _, unitRef := range call.Meta.UnitRefs {
			unitsToUse = append(unitsToUse, CallUnit{UnitRef: unitRef})
		}
	}
	if len(unitsToUse) > 0 {
		sources := []map[string]any{}
		for _, unit := range unitsToUse {
			entry := map[string]any{"pos": unit.Offset, "src": unit.UnitRef}
			if unit.Label != "" {
				entry["tag"] = unit.Label
			}
			sources = append(sources, entry)
		}
		callMap["sources"] = sources
		callMap["source"] = unitsToUse[0].UnitRef
	} else {
		callMap["source"] = 0
	}
	if call.Frequency > 0 {
		callMap["frequency"] = call.Frequency
	}

	if call.Duration > 0 {
		callMap["duration"] = call.Duration
	}

	return json.Marshal(callMap)
}

type Calls struct {
	controller *Controller
}

func NewCalls(controller *Controller) *Calls {
	return &Calls{
		controller: controller,
	}
}

// CheckDuplicateByHash queries the DB for any call on the same system+talkgroup
// whose PCM content hash matches this call's hash. A hash match means the decoded
// audio samples are bit-identical — a guaranteed duplicate regardless of how far
// apart the timestamps are. No time window is needed or applied.
func (calls *Calls) CheckDuplicateByHash(call *Call, db *Database) (bool, error) {
	if call.AudioHash == "" || call.System == nil || call.Talkgroup == nil {
		return false, nil
	}

	formatError := errorFormatter("calls", "checkduplicatebyhash")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	query := fmt.Sprintf(
		`SELECT COUNT(*) FROM "calls" WHERE "audioHash" = $1 AND "systemId" = %d AND "talkgroupId" = %d`,
		call.System.Id, call.Talkgroup.Id,
	)

	var count int
	if err := db.Sql.QueryRowContext(ctx, query, call.AudioHash).Scan(&count); err != nil {
		return false, formatError(err, query)
	}
	return count > 0, nil
}

// CheckDuplicateByTimestamp is the last-pass duplicate check after arrival-time
// matching. It looks for a prior call on the same system+talkgroup whose radio
// (P25) timestamp is within ±windowMs. Soft radio-ID guard: known different
// unit IDs do not match; missing sources still allow a timestamp match. Feeder
// and API key are never considered. windowMs 0 disables this pass. When spanMs
// is positive, a prior call with a known length only matches if its audio
// overlaps [timestamp, timestamp+spanMs].
func (calls *Calls) CheckDuplicateByTimestamp(call *Call, db *Database, windowMs uint, spanMs int64) (bool, error) {
	if call.System == nil || call.Talkgroup == nil || windowMs == 0 {
		return false, nil
	}
	ts := call.Timestamp.UnixMilli()
	if ts == 0 {
		return false, nil
	}

	formatError := errorFormatter("calls", "checkduplicatebytimestamp")

	from := ts - int64(windowMs)
	to := ts + int64(windowMs)
	incomingSource := callPrimarySource(call)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	query := fmt.Sprintf(
		`SELECT (
			SELECT cu."unitRef" FROM "callUnits" cu
			WHERE cu."callId" = c."callId" AND cu."unitRef" > 0
			ORDER BY cu."offset" ASC LIMIT 1
		) AS "source", c."timestamp", c."audioDuration"
		FROM "calls" c
		WHERE c."timestamp" BETWEEN %d AND %d
		  AND c."systemId" = %d AND c."talkgroupId" = %d`,
		from, to, call.System.Id, call.Talkgroup.Id,
	)

	rows, err := db.Sql.QueryContext(ctx, query)
	if err != nil {
		return false, formatError(err, query)
	}
	defer rows.Close()

	for rows.Next() {
		var priorSource sql.NullInt64
		var priorStart int64
		var priorDuration sql.NullFloat64
		if err := rows.Scan(&priorSource, &priorStart, &priorDuration); err != nil {
			return false, formatError(err, query)
		}
		var prior uint
		if priorSource.Valid && priorSource.Int64 > 0 {
			prior = uint(priorSource.Int64)
		}
		if sourcesDisproveReceivedAtDuplicate(incomingSource, prior) {
			continue
		}
		if spanMs > 0 && priorDuration.Valid && priorDuration.Float64 > 0 &&
			!timestampSpansOverlap(priorStart, int64(priorDuration.Float64*1000), ts, spanMs) {
			continue
		}
		return true, nil
	}
	if err := rows.Err(); err != nil {
		return false, formatError(err, query)
	}
	return false, nil
}

// CheckCoveredByStoredCall is true when at least half of the call's audio falls
// inside a call already stored on the same talkgroup. Start times of two
// sites' copies can differ by seconds when one site caught only part of it.
func (calls *Calls) CheckCoveredByStoredCall(call *Call, db *Database, spanMs int64) (bool, error) {
	if call.System == nil || call.Talkgroup == nil || spanMs <= 0 {
		return false, nil
	}
	ts := call.Timestamp.UnixMilli()
	if ts == 0 {
		return false, nil
	}

	formatError := errorFormatter("calls", "checkcoveredbystoredcall")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	query := fmt.Sprintf(
		`SELECT c."timestamp", c."audioDuration" FROM "calls" c
		WHERE c."timestamp" BETWEEN %d AND %d
		  AND c."systemId" = %d AND c."talkgroupId" = %d AND c."audioDuration" > 0`,
		ts-120000, ts+spanMs, call.System.Id, call.Talkgroup.Id,
	)

	rows, err := db.Sql.QueryContext(ctx, query)
	if err != nil {
		return false, formatError(err, query)
	}
	defer rows.Close()

	for rows.Next() {
		var priorStart int64
		var priorDuration float64
		if err := rows.Scan(&priorStart, &priorDuration); err != nil {
			return false, formatError(err, query)
		}
		if coveredByStoredCall(priorStart, int64(priorDuration*1000), ts, spanMs) {
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, formatError(err, query)
	}
	return false, nil
}

func coveredByStoredCall(storedStart int64, storedDuration int64, start int64, duration int64) bool {
	if duration <= 0 || storedDuration <= 0 {
		return false
	}
	end := start + duration
	if storedEnd := storedStart + storedDuration; storedEnd < end {
		end = storedEnd
	}
	begin := start
	if storedStart > begin {
		begin = storedStart
	}
	return (end-begin)*2 >= duration
}

func timestampSpansOverlap(aStart int64, aDuration int64, bStart int64, bDuration int64) bool {
	return aStart < bStart+bDuration && bStart < aStart+aDuration
}

// receivedAtDuplicateWindowFromMs converts the admin "arrival match window"
// option into a duration. Zero / unset falls back to the historical 1s default
// used when this path was hardcoded (before the option was wired through).
func receivedAtDuplicateWindowFromMs(ms uint) time.Duration {
	if ms == 0 {
		return time.Second
	}
	if ms < 100 {
		ms = 100
	}
	if ms > 30000 {
		ms = 30000
	}
	return time.Duration(ms) * time.Millisecond
}

// callPrimarySource returns the first positive upload `source` (unit/radio ID) on
// the call, or 0 when unknown. Parsers map form/JSON `source` / `sources` into
// call.Units[].UnitRef (and Meta.UnitRefs); there is no separate Call.Source field.
func callPrimarySource(call *Call) uint {
	if call == nil {
		return 0
	}
	for _, unit := range call.Units {
		if unit.UnitRef > 0 {
			return unit.UnitRef
		}
	}
	for _, ref := range call.Meta.UnitRefs {
		if ref > 0 {
			return ref
		}
	}
	return 0
}

// sourcesDisproveReceivedAtDuplicate is a soft trunking guard: when both sides
// have a known source (radio ID) and they differ, time-based matching alone
// should not drop the later call. If either source is missing/zero, return false
// so normal duplicate detection still applies (VHF analog / unknown unit).
func sourcesDisproveReceivedAtDuplicate(a, b uint) bool {
	return a > 0 && b > 0 && a != b
}

// CheckDuplicateByReceivedAt looks for a prior call on the same system+talkgroup
// whose server-arrival time (receivedAt) is within windowMs of this call's
// arrival. Soft radio-ID guard: known different unit IDs do not count as
// duplicates. Missing IDs fall back to arrival-time only. Feeder and API key
// are never considered.
//
// Forwarded calls are excluded from this check — a call that arrived via
// downstream forwarding will always have a different receivedAt than the original,
// and we must not flag it as a duplicate of itself.
func (calls *Calls) CheckDuplicateByReceivedAt(call *Call, db *Database, windowMs uint) (bool, error) {
	if call.System == nil || call.Talkgroup == nil {
		return false, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	arrivedAt := time.Now()
	if !call.ReceivedAt.IsZero() {
		arrivedAt = call.ReceivedAt
	}
	window := receivedAtDuplicateWindowFromMs(windowMs)
	windowStart := arrivedAt.Add(-window)
	incomingSource := callPrimarySource(call)

	query := fmt.Sprintf(
		`SELECT (
			SELECT cu."unitRef" FROM "callUnits" cu
			WHERE cu."callId" = c."callId" AND cu."unitRef" > 0
			ORDER BY cu."offset" ASC LIMIT 1
		) AS "source"
		FROM "calls" c
		WHERE c."systemId" = %d AND c."talkgroupId" = %d
		  AND c."receivedAt" >= $1 AND c."receivedAt" <= $2`,
		call.System.Id, call.Talkgroup.Id,
	)

	rows, err := db.Sql.QueryContext(ctx, query, windowStart, arrivedAt)
	if err != nil {
		return false, err
	}
	defer rows.Close()

	for rows.Next() {
		var priorSource sql.NullInt64
		if err := rows.Scan(&priorSource); err != nil {
			return false, err
		}
		var prior uint
		if priorSource.Valid && priorSource.Int64 > 0 {
			prior = uint(priorSource.Int64)
		}
		if !sourcesDisproveReceivedAtDuplicate(incomingSource, prior) {
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	return false, nil
}

func (calls *Calls) GetCall(id uint64) (*Call, error) {
	var (
		err   error
		query string
		rows  *sql.Rows
		tx    *sql.Tx

		patch       string
		systemId    uint64
		talkgroupId uint64
		timestamp   int64
		frequency   sql.NullInt64
	)

	formatError := errorFormatter("calls", "getcall")

	// Check if this call is currently delayed
	if calls.controller.Delayer.IsCallDelayed(id) {
		return nil, formatError(fmt.Errorf("call %d is currently delayed and not available for playback", id), "")
	}

	// Add timeout context to prevent indefinite blocking
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if tx, err = calls.controller.Database.Sql.BeginTx(ctx, nil); err != nil {
		return nil, formatError(err, "")
	}

	call := Call{Id: id}

	if calls.controller.Database.Config.DbType == DbTypePostgresql {
		query = fmt.Sprintf(`SELECT c."audio", c."audioPath", c."audioFilename", c."audioMime", c."siteRef", c."timestamp", STRING_AGG(CAST(COALESCE(cpt."talkgroupRef", 0) AS text), ','), sy."systemId", t."talkgroupId", c."frequency", c."toneSequence", c."hasTones", c."transcript", c."reviewedTranscript", c."trainingReviewStatus", c."transcriptConfidence", c."transcriptionStatus", c."alertSummary" FROM "calls" AS c LEFT JOIN "callPatches" AS cp on cp."callId" = c."callId" LEFT JOIN "talkgroups" AS cpt ON cpt."talkgroupId" = cp."talkgroupId" LEFT JOIN "systems" AS sy ON sy."systemId" = c."systemId" LEFT JOIN "talkgroups" AS t ON t."talkgroupId" = c."talkgroupId" WHERE c."callId" = %d GROUP BY c."callId", c."audio", c."audioPath", c."audioFilename", c."audioMime", c."siteRef", c."timestamp", sy."systemId", t."talkgroupId", c."frequency", c."toneSequence", c."hasTones", c."transcript", c."reviewedTranscript", c."trainingReviewStatus", c."transcriptConfidence", c."transcriptionStatus", c."alertSummary"`, id)

	} else {
		query = fmt.Sprintf(`SELECT c."audio", c."audioPath", c."audioFilename", c."audioMime", c."siteRef", c."timestamp", GROUP_CONCAT(COALESCE(cpt."talkgroupRef", 0)), sy."systemId", t."talkgroupId", c."frequency", c."toneSequence", c."hasTones", c."transcript", c."reviewedTranscript", c."trainingReviewStatus", c."transcriptConfidence", c."transcriptionStatus", c."alertSummary" FROM "calls" AS c LEFT JOIN "callPatches" AS cp on cp."callId" = c."callId" LEFT JOIN "talkgroups" AS cpt ON cpt."talkgroupId" = cp."talkgroupId" LEFT JOIN "systems" AS sy ON sy."systemId" = c."systemId" LEFT JOIN "talkgroups" AS t ON t."talkgroupId" = c."talkgroupId" WHERE c."callId" = %d GROUP BY c."callId", c."audio", c."audioPath", c."audioFilename", c."audioMime", c."siteRef", c."timestamp", sy."systemId", t."talkgroupId", c."frequency", c."toneSequence", c."hasTones", c."transcript", c."reviewedTranscript", c."trainingReviewStatus", c."transcriptConfidence", c."transcriptionStatus", c."alertSummary"`, id)
	}

	var toneSequenceJson sql.NullString
	var transcript sql.NullString
	var reviewedTranscript sql.NullString
	var trainingReviewStatus sql.NullString
	var transcriptConfidence sql.NullFloat64
	var transcriptionStatus sql.NullString
	var alertSummary sql.NullString

	if err = tx.QueryRow(query).Scan(&call.Audio, &call.AudioPath, &call.AudioFilename, &call.AudioMime, &call.SiteRef, &timestamp, &patch, &systemId, &talkgroupId, &frequency, &toneSequenceJson, &call.HasTones, &transcript, &reviewedTranscript, &trainingReviewStatus, &transcriptConfidence, &transcriptionStatus, &alertSummary); err != nil && err != sql.ErrNoRows {
		tx.Rollback()
		return nil, formatError(err, query)
	}

	call.Timestamp = time.UnixMilli(timestamp)

	if frequency.Valid && frequency.Int64 > 0 {
		call.Frequency = uint(frequency.Int64)
		call.Frequencies = []CallFrequency{
			{
				Frequency: call.Frequency,
			},
		}
	}

	// Parse tone sequence
	if toneSequenceJson.Valid && toneSequenceJson.String != "" && toneSequenceJson.String != "[]" {
		var toneSequence ToneSequence
		if err := json.Unmarshal([]byte(toneSequenceJson.String), &toneSequence); err == nil {
			call.ToneSequence = &toneSequence
			call.HasTones = len(toneSequence.Tones) > 0
		}
	}

	// Load transcript
	if transcript.Valid {
		call.Transcript = transcript.String
	}
	if reviewedTranscript.Valid {
		call.ReviewedTranscript = reviewedTranscript.String
	}
	if trainingReviewStatus.Valid {
		call.TrainingReviewStatus = trainingReviewStatus.String
	}
	if transcriptConfidence.Valid {
		call.TranscriptConfidence = transcriptConfidence.Float64
	}
	if transcriptionStatus.Valid {
		call.TranscriptionStatus = transcriptionStatus.String
	}
	if alertSummary.Valid {
		call.AlertSummary = alertSummary.String
	}

	if len(patch) > 0 {
		for _, s := range strings.Split(patch, ",") {
			if i, err := strconv.Atoi(s); err == nil && i > 0 {
				call.Patches = append(call.Patches, uint(i))
			}
		}
	}

	if system, ok := calls.controller.Systems.GetSystemById(systemId); ok {
		call.System = system

	} else {
		tx.Rollback()
		return nil, formatError(fmt.Errorf("cannot retrieve system id %d for call id %d", systemId, call.Id), "")
	}

	if talkgroup, ok := call.System.Talkgroups.GetTalkgroupById(talkgroupId); ok {
		call.Talkgroup = talkgroup

	} else {
		tx.Rollback()
		return nil, formatError(fmt.Errorf("cannot retrieve talkgroup id %d for call id %d", talkgroupId, call.Id), "")
	}

	query = fmt.Sprintf(`SELECT "offset", "unitRef", COALESCE("label", '') FROM "callUnits" WHERE "callId" = %d ORDER BY "offset" ASC`, id)
	if rows, err = tx.Query(query); err != nil {
		tx.Rollback()
		return nil, formatError(err, query)
	}

	for rows.Next() {
		unit := CallUnit{}

		if err = rows.Scan(&unit.Offset, &unit.UnitRef, &unit.Label); err != nil {
			break
		}

		call.Units = append(call.Units, unit)
	}

	rows.Close()

	if err != nil {
		tx.Rollback()
		return nil, formatError(err, query)
	}

	if err = tx.Commit(); err != nil {
		tx.Rollback()
		return nil, formatError(err, "")
	}

	call.Audio = calls.loadAudio(call.AudioPath, call.Audio)

	return &call, nil
}

// GetCallsBulk fetches multiple calls in 3 queries instead of N×2 round-trips.
//
//	Query 1 — metadata + patches (no audio blob; avoids GROUP BY on blobs):
//	          callId, timestamp, patches, systemId, talkgroupId, frequency,
//	          toneSequence, hasTones, transcript, transcriptConfidence,
//	          transcriptionStatus, alertSummary
//	Query 2 — audio bytes + filenames: callId, audio, audioFilename, audioMime, siteRef
//	Query 3 — units:                   callId, offset, unitRef, label
//
// Any IDs currently in the delay queue are silently skipped.
func (calls *Calls) GetCallsBulk(ids []uint64) []*Call {
	if len(ids) == 0 {
		return nil
	}

	// Filter out calls currently being held in the delay queue.
	var active []uint64
	for _, id := range ids {
		if !calls.controller.Delayer.IsCallDelayed(id) {
			active = append(active, id)
		}
	}
	if len(active) == 0 {
		return nil
	}

	// Build the IN clause (safe: IDs are uint64, no user input).
	inParts := make([]string, len(active))
	for i, id := range active {
		inParts[i] = strconv.FormatUint(id, 10)
	}
	inClause := strings.Join(inParts, ",")

	// --- Query 1: metadata ---
	// Audio blobs are intentionally excluded from this query so they don't
	// participate in the GROUP BY (which would force a full blob comparison
	// for every row in the aggregation).
	var metaQuery string
	if calls.controller.Database.Config.DbType == DbTypePostgresql {
		metaQuery = `SELECT c."callId", c."timestamp", STRING_AGG(CAST(COALESCE(cpt."talkgroupRef", 0) AS text), ','), sy."systemId", t."talkgroupId", c."frequency", c."toneSequence", c."hasTones", c."transcript", c."transcriptConfidence", c."transcriptionStatus", c."alertSummary" FROM "calls" AS c LEFT JOIN "callPatches" AS cp ON cp."callId" = c."callId" LEFT JOIN "talkgroups" AS cpt ON cpt."talkgroupId" = cp."talkgroupId" LEFT JOIN "systems" AS sy ON sy."systemId" = c."systemId" LEFT JOIN "talkgroups" AS t ON t."talkgroupId" = c."talkgroupId" WHERE c."callId" IN (` + inClause + `) GROUP BY c."callId", c."timestamp", sy."systemId", t."talkgroupId", c."frequency", c."toneSequence", c."hasTones", c."transcript", c."transcriptConfidence", c."transcriptionStatus", c."alertSummary" ORDER BY c."timestamp" ASC`
	} else {
		metaQuery = `SELECT c."callId", c."timestamp", GROUP_CONCAT(COALESCE(cpt."talkgroupRef", 0)), sy."systemId", t."talkgroupId", c."frequency", c."toneSequence", c."hasTones", c."transcript", c."transcriptConfidence", c."transcriptionStatus", c."alertSummary" FROM "calls" AS c LEFT JOIN "callPatches" AS cp ON cp."callId" = c."callId" LEFT JOIN "talkgroups" AS cpt ON cpt."talkgroupId" = cp."talkgroupId" LEFT JOIN "systems" AS sy ON sy."systemId" = c."systemId" LEFT JOIN "talkgroups" AS t ON t."talkgroupId" = c."talkgroupId" WHERE c."callId" IN (` + inClause + `) GROUP BY c."callId" ORDER BY c."timestamp" ASC`
	}

	metaRows, err := calls.controller.Database.Sql.Query(metaQuery)
	if err != nil {
		return nil
	}
	defer metaRows.Close()

	byId := make(map[uint64]*Call, len(active))
	var ordered []*Call

	for metaRows.Next() {
		var id uint64
		var patch string
		var systemId, talkgroupId uint64
		var timestamp int64
		var frequency sql.NullInt64
		var toneSeqJson, transcript, transcriptionStatus, alertSummary sql.NullString
		var transcriptConfidence sql.NullFloat64
		var hasTones bool

		if err = metaRows.Scan(&id, &timestamp, &patch, &systemId, &talkgroupId, &frequency, &toneSeqJson, &hasTones, &transcript, &transcriptConfidence, &transcriptionStatus, &alertSummary); err != nil {
			continue
		}

		call := &Call{Id: id}
		call.Timestamp = time.UnixMilli(timestamp)

		if frequency.Valid && frequency.Int64 > 0 {
			call.Frequency = uint(frequency.Int64)
			call.Frequencies = []CallFrequency{{Frequency: call.Frequency}}
		}
		if toneSeqJson.Valid && toneSeqJson.String != "" && toneSeqJson.String != "[]" {
			var ts ToneSequence
			if json.Unmarshal([]byte(toneSeqJson.String), &ts) == nil {
				call.ToneSequence = &ts
				call.HasTones = len(ts.Tones) > 0
			}
		} else {
			call.HasTones = hasTones
		}
		if transcript.Valid {
			call.Transcript = transcript.String
		}
		if transcriptConfidence.Valid {
			call.TranscriptConfidence = transcriptConfidence.Float64
		}
		if transcriptionStatus.Valid {
			call.TranscriptionStatus = transcriptionStatus.String
		}
		if alertSummary.Valid {
			call.AlertSummary = alertSummary.String
		}
		if len(patch) > 0 {
			for _, s := range strings.Split(patch, ",") {
				if i, err2 := strconv.Atoi(s); err2 == nil && i > 0 {
					call.Patches = append(call.Patches, uint(i))
				}
			}
		}
		if system, ok := calls.controller.Systems.GetSystemById(systemId); ok {
			call.System = system
		} else {
			continue
		}
		if tg, ok := call.System.Talkgroups.GetTalkgroupById(talkgroupId); ok {
			call.Talkgroup = tg
		} else {
			continue
		}

		byId[id] = call
		ordered = append(ordered, call)
	}
	metaRows.Close()

	if len(byId) == 0 {
		return nil
	}

	// --- Query 2: audio blobs ---
	audioRows, err := calls.controller.Database.Sql.Query(
		`SELECT "callId", "audio", "audioPath", "audioFilename", "audioMime", "siteRef" FROM "calls" WHERE "callId" IN (` + inClause + `)`)
	if err == nil {
		defer audioRows.Close()
		for audioRows.Next() {
			var cid uint64
			var audio []byte
			var audioPath, filename, mime, siteRef string
			if audioRows.Scan(&cid, &audio, &audioPath, &filename, &mime, &siteRef) == nil {
				if c, ok := byId[cid]; ok {
					c.AudioPath = audioPath
					c.Audio = audio
					c.AudioFilename = filename
					c.AudioMime = mime
					c.SiteRef = siteRef
				}
			}
		}
	}

	for _, c := range ordered {
		if c.AudioPath != "" {
			c.Audio = calls.loadAudio(c.AudioPath, c.Audio)
		}
	}

	// --- Query 3: units ---
	unitRows, err := calls.controller.Database.Sql.Query(
		`SELECT "callId", "offset", "unitRef", COALESCE("label", '') FROM "callUnits" WHERE "callId" IN (` + inClause + `) ORDER BY "callId", "offset" ASC`)
	if err == nil {
		defer unitRows.Close()
		for unitRows.Next() {
			var cid uint64
			unit := CallUnit{}
			if unitRows.Scan(&cid, &unit.Offset, &unit.UnitRef, &unit.Label) == nil {
				if c, ok := byId[cid]; ok {
					c.Units = append(c.Units, unit)
				}
			}
		}
	}

	return ordered
}

const (
	callPruneBatch = 500
	callPrunePause = 50 * time.Millisecond
)

// Prune deletes calls past their retention (talkgroup > system > defaultPruneDays)
// and returns how many were deleted. On PostgreSQL each batch commits on its own,
// so a restart keeps the progress already made and locks are held only briefly.
func (calls *Calls) Prune(db *Database, defaultPruneDays uint) (int64, error) {
	nowMs := time.Now().UnixMilli()
	dayMs := int64(24 * 60 * 60 * 1000)

	effectiveDaysExpr := fmt.Sprintf(`CASE
		WHEN t."retentionDays" > 0 THEN t."retentionDays"
		WHEN s."retentionDays" > 0 THEN s."retentionDays"
		ELSE %d
	END`, defaultPruneDays)

	if db.Config.DbType != DbTypePostgresql {
		query := fmt.Sprintf(`DELETE FROM "calls" WHERE "callId" IN (
SELECT c."callId" FROM "calls" c
INNER JOIN "talkgroups" t ON c."talkgroupId" = t."talkgroupId"
INNER JOIN "systems" s ON c."systemId" = s."systemId"
WHERE (%s) > 0
	AND c."timestamp" < (? - CAST((%s) AS INTEGER) * %d))`, effectiveDaysExpr, effectiveDaysExpr, dayMs)
		n, err := calls.deleteCalls(db, query, nowMs)
		if err != nil {
			return n, fmt.Errorf("%s in %s", err, query)
		}
		return n, nil
	}

	// The shortest retention in use bounds the search, so the timestamp index is
	// used instead of reading every call.
	var minDays sql.NullInt64
	query := fmt.Sprintf(`SELECT MIN(d.days) FROM (SELECT (%s)::bigint AS days FROM "talkgroups" t INNER JOIN "systems" s ON s."systemId" = t."systemId") d WHERE d.days > 0`, effectiveDaysExpr)
	if err := db.Sql.QueryRow(query).Scan(&minDays); err != nil {
		return 0, fmt.Errorf("%s in %s", err, query)
	}
	if !minDays.Valid {
		return 0, nil
	}
	newest := nowMs - minDays.Int64*dayMs

	// Cast retention days and dayMs to bigint before multiply — integer *
	// integer overflows for any retention >= 25 days (25 * 86400000 > 2^31-1).
	query = fmt.Sprintf(`SELECT c."callId", c."timestamp" FROM "calls" c
INNER JOIN "talkgroups" t ON c."talkgroupId" = t."talkgroupId"
INNER JOIN "systems" s ON c."systemId" = s."systemId"
WHERE c."timestamp" >= $1::bigint AND c."timestamp" < $2::bigint
	AND (%s) > 0
	AND c."timestamp" < ($3::bigint - ((%s)::bigint * %d::bigint))
ORDER BY c."timestamp" LIMIT %d`, effectiveDaysExpr, effectiveDaysExpr, dayMs, callPruneBatch)

	var (
		total    int64
		from     = int64(math.MinInt64)
		lastNote = time.Now()
	)
	for {
		ids, last, err := calls.pruneBatch(db, query, from, newest, nowMs)
		if err != nil {
			return total, fmt.Errorf("%s in %s", err, query)
		}
		if len(ids) == 0 {
			return total, nil
		}
		n, err := calls.deleteCalls(db, `DELETE FROM "calls" WHERE "callId" = ANY($1)`, ids)
		total += n
		if err != nil {
			return total, fmt.Errorf("delete calls: %w", err)
		}
		// Everything older was deleted or is kept by a longer retention, so the
		// next batch starts here. Calls sharing this timestamp are still included.
		from = last
		if time.Since(lastNote) > 5*time.Minute {
			lastNote = time.Now()
			calls.controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("database pruning: %d calls deleted so far, now at %s", total, time.UnixMilli(last).UTC().Format("2006-01-02 15:04")))
		}
		time.Sleep(callPrunePause)
	}
}

func (calls *Calls) pruneBatch(db *Database, query string, from, newest, nowMs int64) (ids pq.Int64Array, last int64, err error) {
	rows, err := db.Sql.Query(query, from, newest, nowMs)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id, &last); err != nil {
			return nil, 0, err
		}
		ids = append(ids, id)
	}
	return ids, last, rows.Err()
}

func (calls *Calls) PurgeAll(db *Database) error {
	query := `DELETE FROM "calls"`

	if _, err := calls.deleteCalls(db, query); err != nil {
		return fmt.Errorf("%s in %s", err, query)
	}

	return nil
}

func (calls *Calls) DeleteByIDs(db *Database, ids []uint64) error {
	if len(ids) == 0 {
		return nil
	}

	var placeholders []string
	var args []interface{}
	for i, id := range ids {
		if db.Config.DbType == DbTypePostgresql {
			placeholders = append(placeholders, fmt.Sprintf("$%d", i+1))
		} else {
			placeholders = append(placeholders, "?")
		}
		args = append(args, id)
	}

	query := fmt.Sprintf(`DELETE FROM "calls" WHERE "callId" IN (%s)`, strings.Join(placeholders, ", "))

	if _, err := calls.deleteCalls(db, query, args...); err != nil {
		return fmt.Errorf("%s in %s", err, query)
	}

	return nil
}

// playbackSearchRowPlayableNow matches CAL playback gates for list rows: user/group
// access and per-call effective delay. Global delayed-queue rows are already excluded
// by the Search SQL (LEFT JOIN delayed … d."callId" IS NULL); do not call
// Delayer.IsCallDelayed here — it would issue one SELECT per row and stall playback.
func (calls *Calls) playbackSearchRowPlayableNow(client *Client, sr CallsSearchResult) bool {
	if calls.controller == nil || client == nil {
		return true
	}
	if client.BypassPlaybackSearchACL {
		return true
	}
	call := &Call{
		Id:        sr.Id,
		Timestamp: sr.Timestamp,
		System:    &System{SystemRef: sr.System},
		Talkgroup: &Talkgroup{TalkgroupRef: sr.Talkgroup},
	}
	if system, ok := calls.controller.Systems.GetSystemByRef(sr.System); ok {
		call.System = system
		if talkgroup, ok := system.Talkgroups.GetTalkgroupByRef(sr.Talkgroup); ok {
			call.Talkgroup = talkgroup
		}
	}
	if calls.controller.scopeRestricted(client) {
		if client.User == nil {
			if !calls.controller.anonymousAllowed(client.ListenLink) || !calls.controller.anonymousHasCallAccess(client.ListenLink, call) {
				return false
			}
		} else if !calls.controller.userHasAccess(client.User, call) {
			return false
		}
	}
	return calls.controller.callReleasedForClient(client, call)
}

func (calls *Calls) Search(searchOptions *CallsSearchOptions, client *Client) (*CallsSearchResults, error) {
	const (
		ascOrder  = "ASC"
		descOrder = "DESC"
	)

	var (
		err  error
		rows *sql.Rows

		limit  uint
		offset uint
		order  string
		query  string

		timestamp int64
	)

	db := client.Controller.Database

	formatError := errorFormatter("calls", "search")

	searchResults := &CallsSearchResults{
		Options: searchOptions,
		Results: []CallsSearchResult{},
	}

	calls.controller.Logs.LogEvent(LogLevelInfo, "Client access evaluation complete")

	// Determine sort order early so we can use it for date filtering
	switch v := searchOptions.Sort.(type) {
	case int:
		if v < 0 {
			order = descOrder
		} else {
			order = ascOrder
		}
	default:
		order = ascOrder
	}

	// Build WHERE conditions using slice-based approach (like v6)
	where := []string{
		`c."systemId" > 0`,
		`c."talkgroupId" > 0`,
		`c."systemRef" > 0`,
		`c."talkgroupRef" > 0`,
		`d."callId" IS NULL`,
	}

	// System/Talkgroup filters (added first for optimal index usage)
	switch v := searchOptions.System.(type) {
	case uint:
		conditions := []string{
			fmt.Sprintf(`c."systemRef" = %d`, v),
		}
		tgRefs := searchOptions.resolvedTalkgroupRefs()
		switch len(tgRefs) {
		case 0:
			// All talkgroups on this system
		case 1:
			conditions = append(conditions, fmt.Sprintf(`c."talkgroupRef" = %d`, tgRefs[0]))
		default:
			parts := make([]string, len(tgRefs))
			for i, id := range tgRefs {
				parts[i] = fmt.Sprintf("%d", id)
			}
			conditions = append(conditions, fmt.Sprintf(`c."talkgroupRef" IN (%s)`, strings.Join(parts, ", ")))
		}
		if len(conditions) > 0 {
			where = append(where, fmt.Sprintf("(%s)", strings.Join(conditions, " AND ")))
		}
	}

	switch v := searchOptions.Group.(type) {
	case string:
		groupConditions := []string{}
		for id, m := range client.GroupsMap[v] {
			in := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(fmt.Sprintf("%v", m), " ", ", "), "[", "("), "]", ")")
			groupConditions = append(groupConditions, fmt.Sprintf(`(c."systemRef" = %d AND c."talkgroupRef" IN %s)`, id, in))
		}
		if len(groupConditions) > 0 {
			where = append(where, fmt.Sprintf("(%s)", strings.Join(groupConditions, " OR ")))
		}
	}

	switch v := searchOptions.Tag.(type) {
	case string:
		tagConditions := []string{}
		for id, m := range client.TagsMap[v] {
			in := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(fmt.Sprintf("%v", m), " ", ", "), "[", "("), "]", ")")
			tagConditions = append(tagConditions, fmt.Sprintf(`(c."systemRef" = %d AND c."talkgroupRef" IN %s)`, id, in))
		}
		if len(tagConditions) > 0 {
			where = append(where, fmt.Sprintf("(%s)", strings.Join(tagConditions, " OR ")))
		}
	}

	// Calculate the effective delay for this specific client
	var effectiveDelay uint = 0

	if calls.controller.requiresUserAuth() && client.User != nil {
		for _, delay := range client.User.talkgroupDelaysMap {
			if delay > 0 && (effectiveDelay == 0 || delay < effectiveDelay) {
				effectiveDelay = delay
			}
		}

		if effectiveDelay == 0 {
			for _, delay := range client.User.systemDelaysMap {
				if delay > 0 && (effectiveDelay == 0 || delay < effectiveDelay) {
					effectiveDelay = delay
				}
			}
		}

		if effectiveDelay == 0 && client.User.Delay > 0 {
			effectiveDelay = uint(client.User.Delay)
		}

		if effectiveDelay == 0 {
			effectiveDelay = calls.controller.Options.DefaultSystemDelay
		}
	} else if client.User == nil && !client.BypassPlaybackSearchACL && calls.controller.anonymousAllowed(client.ListenLink) {
		effectiveDelay = calls.controller.anonymousMinDelay(client.ListenLink, calls.controller.Options.DefaultSystemDelay)
	} else {
		effectiveDelay = calls.controller.Options.DefaultSystemDelay
	}

	// Apply the delay filtering
	if effectiveDelay > 0 {
		now := time.Now()
		delayDuration := time.Duration(effectiveDelay) * time.Minute
		cutoffTime := now.Add(-delayDuration)
		cutoffTimeMs := cutoffTime.UnixMilli()

		// Add delay condition: only include calls older than the delay period
		where = append(where, fmt.Sprintf(`c."timestamp" <= %d`, cutoffTimeMs))
	}

	// Date filter - use simple comparisons instead of BETWEEN (like v6/Python)
	switch v := searchOptions.Date.(type) {
	case time.Time:
		selectedDateMs := v.UnixMilli()
		// When a date is selected, always show calls from that date forward (>=)
		// The sort order (ASC/DESC) controls whether oldest or newest are shown first
		where = append(where, fmt.Sprintf(`c."timestamp" >= %d`, selectedDateMs))
	default:
		// No date selected - for large databases, limit scan range when sorting DESC (newest first)
		// This prevents full table scans on 50M+ record databases
		// For DESC order (newest first), default to last 24 hours to optimize index usage
		// For ASC order (oldest first), no default filter - let user see oldest calls
		if order == descOrder {
			now := time.Now()
			// Default to 24 hours back for newest-first searches without a date
			defaultLookback := now.Add(-24 * time.Hour)
			defaultLookbackMs := defaultLookback.UnixMilli()
			where = append(where, fmt.Sprintf(`c."timestamp" >= %d`, defaultLookbackMs))
			calls.controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("Search: No date selected, applying default 24-hour lookback for DESC order (from %s)", defaultLookback.Format("2006-01-02 15:04:05")))
		}
	}

	// Build final WHERE clause
	whereClause := "1=1"
	for _, condition := range where {
		whereClause += " AND " + condition
	}

	// Use the same WHERE clause for delay filtering
	delayWhere := "WHERE " + whereClause

	// Skip expensive MIN/MAX queries for DateStart/DateStop
	// Set defaults - these are informational only and not critical for functionality
	searchResults.DateStart = time.Time{}
	searchResults.DateStop = time.Time{}

	switch v := searchOptions.Limit.(type) {
	case uint:
		limit = uint(math.Min(float64(500), float64(v)))
	default:
		limit = 200
	}

	switch v := searchOptions.Offset.(type) {
	case uint:
		offset = v
	}

	// Skip COUNT(*) query to avoid querying entire database
	// We'll use hasMore flag based on whether we got exactly 'limit' results
	searchResults.Count = 0
	searchResults.HasMore = false

	queryLimit := limit + 1
	baseSelect := fmt.Sprintf(`SELECT c."callId", c."timestamp", c."systemRef", c."talkgroupRef", c."frequency", c."siteRef", (SELECT cu."unitRef" FROM "callUnits" cu WHERE cu."callId" = c."callId" ORDER BY cu."offset" LIMIT 1) as "source", c."audioDuration" FROM "calls" AS c LEFT JOIN "delayed" AS d ON d."callId" = c."callId" %s ORDER BY c."timestamp" %s`, delayWhere, order)

	enforcePlaybackACL := calls.controller.scopeRestricted(client) && !client.BypassPlaybackSearchACL

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if !calls.controller.clientHasFeature(client, "replay") {
		return searchResults, nil
	}

	if enforcePlaybackACL && client.User == nil {
		if !(calls.controller.anonymousAllowed(client.ListenLink) && calls.controller.clientHasFeature(client, "replay")) {
			return searchResults, nil
		}
	}

	if !enforcePlaybackACL {
		query = fmt.Sprintf(`%s LIMIT %d OFFSET %d`, baseSelect, queryLimit, offset)
		calls.controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("Search RESULTS query: %s", query))

		if rows, err = db.Sql.QueryContext(ctx, query); err != nil && err != sql.ErrNoRows {
			return nil, formatError(err, query)
		}

		var totalCalls, includedCalls int

		for rows.Next() {
			searchResult := CallsSearchResult{}
			var frequency sql.NullInt64
			var siteRef sql.NullInt64
			var source sql.NullInt64
			var audioDuration sql.NullFloat64
			if err = rows.Scan(&searchResult.Id, &timestamp, &searchResult.System, &searchResult.Talkgroup, &frequency, &siteRef, &source, &audioDuration); err != nil {
				break
			}

			searchResult.Timestamp = time.UnixMilli(timestamp)
			if searchResult.Timestamp.Year() < 1 || searchResult.Timestamp.Year() > 9999 {
				calls.controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("Skipping call %d with invalid timestamp: %v (year %d out of range)", searchResult.Id, searchResult.Timestamp, searchResult.Timestamp.Year()))
				continue
			}

			if frequency.Valid && frequency.Int64 > 0 {
				searchResult.Frequency = uint(frequency.Int64)
			}
			if siteRef.Valid && siteRef.Int64 > 0 {
				searchResult.Site = uint(siteRef.Int64)
			}
			if source.Valid && source.Int64 > 0 {
				searchResult.Source = uint(source.Int64)
			}
			if audioDuration.Valid && audioDuration.Float64 > 0 {
				searchResult.Duration = audioDuration.Float64
			}
			totalCalls++

			if includedCalls < int(limit) {
				searchResults.Results = append(searchResults.Results, searchResult)
				includedCalls++
			}
		}

		rows.Close()

		if err != nil {
			return nil, formatError(err, "")
		}

		searchResults.Count = uint(len(searchResults.Results))
		searchResults.HasMore = totalCalls > int(limit)
		return searchResults, nil
	}

	const chunkSize uint = 2000
	var skipAllowed uint = offset
	collected := make([]CallsSearchResult, 0, queryLimit)
	var dbScanOffset uint

	for chunks := 0; uint(len(collected)) < queryLimit && chunks < 2000; chunks++ {
		query = fmt.Sprintf(`%s LIMIT %d OFFSET %d`, baseSelect, chunkSize, dbScanOffset)

		var chunkRows *sql.Rows
		if chunkRows, err = db.Sql.QueryContext(ctx, query); err != nil && err != sql.ErrNoRows {
			return nil, formatError(err, query)
		}

		chunkCount := 0
		for chunkRows.Next() {
			chunkCount++
			searchResult := CallsSearchResult{}
			var frequency sql.NullInt64
			var siteRef sql.NullInt64
			var source sql.NullInt64
			var audioDuration sql.NullFloat64
			if err = chunkRows.Scan(&searchResult.Id, &timestamp, &searchResult.System, &searchResult.Talkgroup, &frequency, &siteRef, &source, &audioDuration); err != nil {
				break
			}

			searchResult.Timestamp = time.UnixMilli(timestamp)
			if searchResult.Timestamp.Year() < 1 || searchResult.Timestamp.Year() > 9999 {
				calls.controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("Skipping call %d with invalid timestamp: %v (year %d out of range)", searchResult.Id, searchResult.Timestamp, searchResult.Timestamp.Year()))
				continue
			}

			if frequency.Valid && frequency.Int64 > 0 {
				searchResult.Frequency = uint(frequency.Int64)
			}
			if siteRef.Valid && siteRef.Int64 > 0 {
				searchResult.Site = uint(siteRef.Int64)
			}
			if source.Valid && source.Int64 > 0 {
				searchResult.Source = uint(source.Int64)
			}
			if audioDuration.Valid && audioDuration.Float64 > 0 {
				searchResult.Duration = audioDuration.Float64
			}

			if !calls.playbackSearchRowPlayableNow(client, searchResult) {
				continue
			}

			if skipAllowed > 0 {
				skipAllowed--
				continue
			}

			collected = append(collected, searchResult)
			if uint(len(collected)) >= queryLimit {
				break
			}
		}
		chunkRows.Close()

		if err != nil {
			return nil, formatError(err, "")
		}

		if chunkCount == 0 {
			break
		}
		if chunkCount < int(chunkSize) {
			break
		}
		dbScanOffset += chunkSize
	}

	if len(collected) > int(limit) {
		searchResults.Results = collected[:limit]
		searchResults.HasMore = true
	} else {
		searchResults.Results = collected
		searchResults.HasMore = false
	}
	searchResults.Count = uint(len(searchResults.Results))
	return searchResults, nil
}

func (calls *Calls) WriteCall(call *Call, db *Database) (uint64, error) {
	store := calls.audioStore()
	call.AudioPath = ""
	if store != nil && len(call.Audio) > 0 {
		audioPath, err := store.Save(context.Background(), call.Audio, call.Timestamp, call.AudioFilename, call.AudioMime)
		if err != nil {
			store.warn(fmt.Sprintf("audio storage: %s write failed, keeping call audio in the database: %v", store.Mode(), err))
		}
		call.AudioPath = audioPath
	}

	var id uint64
	err := withPostgresIndexHeal(db, func() error {
		var writeErr error
		id, writeErr = calls.writeCall(call, db)
		return writeErr
	})
	if err != nil && call.AudioPath != "" {
		store.DeleteAsync([]string{call.AudioPath})
		call.AudioPath = ""
	}
	return id, err
}

func (calls *Calls) audioStore() *AudioStore {
	if calls == nil || calls.controller == nil {
		return nil
	}
	return calls.controller.AudioStore
}

// loadAudio resolves a call row's audio from the database column or external storage.
func (calls *Calls) loadAudio(audioPath string, dbAudio []byte) []byte {
	if audioPath == "" {
		return dbAudio
	}
	return calls.audioStore().LoadOrLog(audioPath, dbAudio)
}

// deleteCalls runs a DELETE on "calls" and removes the external audio of the
// deleted rows. The statement must not already have a RETURNING clause.
func (calls *Calls) deleteCalls(db *Database, deleteSQL string, args ...any) (int64, error) {
	rows, err := db.Sql.Query(`WITH d AS (`+deleteSQL+` RETURNING "audioPath") SELECT "audioPath" FROM d`, args...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var (
		count int64
		paths []string
	)
	for rows.Next() {
		var audioPath string
		if err := rows.Scan(&audioPath); err != nil {
			return count, err
		}
		count++
		if audioPath != "" {
			paths = append(paths, audioPath)
		}
	}
	if err := rows.Err(); err != nil {
		return count, err
	}
	calls.audioStore().DeleteAsync(paths)
	return count, nil
}

func (calls *Calls) writeCall(call *Call, db *Database) (uint64, error) {
	var (
		err   error
		query string
		res   sql.Result
		tx    *sql.Tx
	)

	formatError := errorFormatter("calls", "writecall")

	// Add timeout context to prevent indefinite blocking
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if tx, err = db.Sql.BeginTx(ctx, nil); err != nil {
		return 0, formatError(err, "")
	}

	frequencyValue := call.Frequency
	if frequencyValue == 0 && len(call.Frequencies) > 0 {
		if call.Frequencies[0].Frequency > 0 {
			frequencyValue = call.Frequencies[0].Frequency
		}
	}

	if frequencyValue > 0 && call.Frequency == 0 {
		call.Frequency = frequencyValue
	}
	if frequencyValue > 0 && len(call.Frequencies) == 0 {
		call.Frequencies = []CallFrequency{
			{
				Frequency: frequencyValue,
			},
		}
	}

	// Serialize tone sequence
	toneSequenceJson := ""
	if call.ToneSequence != nil {
		if json, err := SerializeToneSequence(call.ToneSequence); err == nil {
			toneSequenceJson = json
		}
	}
	if toneSequenceJson == "" {
		toneSequenceJson = "{}"
	}

	// Default transcription status
	if call.TranscriptionStatus == "" {
		call.TranscriptionStatus = "pending"
	}

	// Determine site by frequency if not already set
	if call.SiteRef == "" && call.System != nil && call.System.Sites != nil && frequencyValue > 0 {
		if site, ok := call.System.Sites.GetSiteByFrequency(frequencyValue); ok {
			call.SiteRef = site.SiteRef
		}
	}

	// Convert SiteRef string to integer for database
	siteRefInt := 0
	if call.SiteRef != "" {
		if val, err := strconv.Atoi(call.SiteRef); err == nil {
			siteRefInt = val
		}
	}

	dbAudio := call.Audio
	if call.AudioPath != "" {
		dbAudio = []byte{}
	}

	if db.Config.DbType == DbTypePostgresql {
		query = fmt.Sprintf(`INSERT INTO "calls" ("audio", "audioFilename", "audioMime", "siteRef", "systemId", "talkgroupId", "systemRef", "talkgroupRef", "timestamp", "frequency", "toneSequence", "hasTones", "transcript", "transcriptConfidence", "transcriptionStatus", "transmissionId", "requestId", "signalJobId", "receivedAt", "audioDuration", "isDuplicate", "audioHash", "audioPath") VALUES ($1, $2, $3, %d, %d, %d, %d, %d, %d, %d, $4, %t, $5, %.2f, $6, $7, $8, $9, NOW(), %.4f, %t, $10, $11) RETURNING "callId"`, siteRefInt, call.System.Id, call.Talkgroup.Id, call.System.SystemRef, call.Talkgroup.TalkgroupRef, call.Timestamp.UnixMilli(), frequencyValue, call.HasTones, call.TranscriptConfidence, call.Duration, call.IsDuplicate)

		err = tx.QueryRow(query, dbAudio, call.AudioFilename, call.AudioMime, toneSequenceJson, call.Transcript, call.TranscriptionStatus, call.TransmissionId, call.RequestId, call.SignalJobId, call.AudioHash, call.AudioPath).Scan(&call.Id)

	} else {
		query = fmt.Sprintf(`INSERT INTO "calls" ("audio", "audioFilename", "audioMime", "siteRef", "systemId", "talkgroupId", "systemRef", "talkgroupRef", "timestamp", "frequency", "toneSequence", "hasTones", "transcript", "transcriptConfidence", "transcriptionStatus", "transmissionId", "requestId", "signalJobId", "receivedAt", "audioDuration", "isDuplicate", "audioHash", "audioPath") VALUES (?, ?, ?, %d, %d, %d, %d, %d, %d, %d, ?, %t, ?, %.2f, ?, ?, ?, ?, CURRENT_TIMESTAMP, %.4f, %t, ?, ?)`, siteRefInt, call.System.Id, call.Talkgroup.Id, call.System.SystemRef, call.Talkgroup.TalkgroupRef, call.Timestamp.UnixMilli(), frequencyValue, call.HasTones, call.TranscriptConfidence, call.Duration, call.IsDuplicate)

		if res, err = tx.Exec(query, dbAudio, call.AudioFilename, call.AudioMime, toneSequenceJson, call.Transcript, call.TranscriptionStatus, call.TransmissionId, call.RequestId, call.SignalJobId, call.AudioHash, call.AudioPath); err == nil {
			if id, err := res.LastInsertId(); err == nil {
				call.Id = uint64(id)
			}
		}
	}

	if err != nil {
		tx.Rollback()
		return 0, formatError(err, query)
	}

	for _, ref := range call.Patches {
		var talkgroupId sql.NullInt64
		query = fmt.Sprintf(`SELECT "talkgroupId" FROM "talkgroups" WHERE "systemId" = %d and "talkgroupRef" = %d`, call.System.Id, ref)
		if err = tx.QueryRow(query).Scan(&talkgroupId); err != nil && err != sql.ErrNoRows {
			tx.Rollback()
			return 0, formatError(err, query)
		}
		if !talkgroupId.Valid {
			continue
		}
		query = fmt.Sprintf(`INSERT INTO "callPatches" ("callId", "talkgroupId") VALUES (%d, %d)`, call.Id, talkgroupId.Int64)
		if _, err = tx.Exec(query); err != nil {
			tx.Rollback()
			return 0, formatError(err, query)
		}
	}

	for _, unit := range call.Units {
		// Skip invalid unitRef values from Trunk Recorder (e.g., -1 which wraps to 18446744073709551615)
		// Trunk Recorder sends -1 when radio ID is unknown or not determined
		// PostgreSQL bigint max is 9223372036854775807, so wrapped values exceed this
		if unit.UnitRef > 9223372036854775807 {
			continue
		}
		query = fmt.Sprintf(`INSERT INTO "callUnits" ("callId", "offset", "unitRef", "label") VALUES (%d, %f, %d, $1)`, call.Id, unit.Offset, unit.UnitRef)
		if _, err = tx.Exec(query, unit.Label); err != nil {
			tx.Rollback()
			return 0, formatError(err, query)
		}
	}

	if err = tx.Commit(); err != nil {
		tx.Rollback()
		return 0, formatError(err, "")
	}

	return uint64(call.Id), nil
}

type CallsSearchOptions struct {
	Date       any    `json:"date,omitempty"`
	Group      any    `json:"group,omitempty"`
	Limit      any    `json:"limit,omitempty"`
	Offset     any    `json:"offset,omitempty"`
	Sort       any    `json:"sort,omitempty"`
	System     any    `json:"system,omitempty"`
	Tag        any    `json:"tag,omitempty"`
	Talkgroup  any    `json:"talkgroup,omitempty"`
	Talkgroups []uint `json:"talkgroups,omitempty"`
}

func NewCallSearchOptions() *CallsSearchOptions {
	return &CallsSearchOptions{}
}

func (searchOptions *CallsSearchOptions) resolvedTalkgroupRefs() []uint {
	if searchOptions == nil {
		return nil
	}
	if len(searchOptions.Talkgroups) > 0 {
		seen := map[uint]bool{}
		out := make([]uint, 0, len(searchOptions.Talkgroups))
		for _, id := range searchOptions.Talkgroups {
			if id == 0 || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, id)
		}
		return out
	}
	switch v := searchOptions.Talkgroup.(type) {
	case uint:
		if v > 0 {
			return []uint{v}
		}
	}
	return nil
}

func (searchOptions *CallsSearchOptions) fromMap(m map[string]any) *CallsSearchOptions {
	switch v := m["date"].(type) {
	case string:
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			searchOptions.Date = t
		}
	}

	switch v := m["group"].(type) {
	case string:
		searchOptions.Group = v
	}

	switch v := m["limit"].(type) {
	case float64:
		searchOptions.Limit = uint(v)
	}

	switch v := m["offset"].(type) {
	case float64:
		searchOptions.Offset = uint(v)
	}

	switch v := m["sort"].(type) {
	case float64:
		searchOptions.Sort = int(v)
	}

	switch v := m["system"].(type) {
	case float64:
		searchOptions.System = uint(v)
	}

	switch v := m["tag"].(type) {
	case string:
		searchOptions.Tag = v
	}

	parseTalkgroupList := func(items []any) []uint {
		out := make([]uint, 0, len(items))
		seen := map[uint]bool{}
		for _, item := range items {
			n, ok := item.(float64)
			if !ok || n <= 0 {
				continue
			}
			id := uint(n)
			if seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, id)
		}
		return out
	}

	switch v := m["talkgroups"].(type) {
	case []any:
		searchOptions.Talkgroups = parseTalkgroupList(v)
	}

	switch v := m["talkgroup"].(type) {
	case float64:
		searchOptions.Talkgroup = uint(v)
	case []any:
		// Back-compat: allow talkgroup as an array too.
		if len(searchOptions.Talkgroups) == 0 {
			searchOptions.Talkgroups = parseTalkgroupList(v)
		}
	}

	return searchOptions
}

type CallsSearchResult struct {
	Id        uint64    `json:"id"`
	System    uint      `json:"system"`
	Talkgroup uint      `json:"talkgroup"`
	Timestamp time.Time `json:"dateTime"`
	Frequency uint      `json:"frequency,omitempty"`
	Source    uint      `json:"source,omitempty"`
	Site      uint      `json:"site,omitempty"`
	Duration  float64   `json:"duration,omitempty"`
}

type CallsSearchResults struct {
	Count     uint                `json:"count"`
	HasMore   bool                `json:"hasMore"`
	DateStart time.Time           `json:"dateStart"`
	DateStop  time.Time           `json:"dateStop"`
	Options   *CallsSearchOptions `json:"options"`
	Results   []CallsSearchResult `json:"results"`
}
