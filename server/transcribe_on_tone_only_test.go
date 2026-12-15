package main

import "testing"

func TestSkipToneOnlyTranscription(t *testing.T) {
	tg := &Talkgroup{TranscribeOnToneOnly: true}
	call := &Call{Talkgroup: tg}
	if !skipToneOnlyTranscription(call) {
		t.Fatal("no tones should skip")
	}
	call.HasTones = true
	if skipToneOnlyTranscription(call) {
		t.Fatal("HasTones should transcribe")
	}
	call.HasTones = false
	call.ToneSequence = &ToneSequence{MatchedToneSets: []*ToneSet{{Id: "a"}}}
	if skipToneOnlyTranscription(call) {
		t.Fatal("matched tone set should transcribe")
	}
	call.Talkgroup.TranscribeOnToneOnly = false
	call.ToneSequence = nil
	if skipToneOnlyTranscription(call) {
		t.Fatal("flag off should never skip")
	}
}
