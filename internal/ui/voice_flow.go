package ui

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/Ashed2127/tertic/internal/theme"
	"github.com/Ashed2127/tertic/internal/voice"
)

// VoiceSessionResult represents the outcome of a voice recording turn
type VoiceSessionResult struct {
	Text      string
	Cancelled bool
	Submitted bool
	ExitMode  bool // When true, signals the parent loop to exit voice mode back to text mode
}

// StartVoiceInputFlow implements the robust voice recording state machine:
// IDLE → RECORDING → STOPPING → RECORDED → TRANSCRIBING → COMPLETED
// Listens for ENTER (to stop), ESC (to cancel), or Ctrl+C (to cancel).
// Guarantees immediate stop and terminal restoration on both Linux and Android Termux.
func StartVoiceInputFlow(ctx context.Context, reader *bufio.Reader, voiceMgr *voice.Manager) VoiceSessionResult {
	th := theme.Current()

	fmt.Printf("\n%s%sVoice Mode%s\n", th.RecordColor, th.Bold, th.Reset)

	activeEng := voiceMgr.ActiveEngine()
	if activeEng == nil {
		fmt.Printf("%sNo speech engine detected (install termux-api or set GEMINI_API_KEY).%s\n", th.Warning, th.Reset)
		fmt.Printf("%sType prompt (or 'cancel' / /text):%s ", th.Muted, th.Reset)
		text, _ := reader.ReadString('\n')
		text = strings.TrimSpace(text)
		lowText := strings.ToLower(text)
		if text == "" || lowText == "cancel" || lowText == "exit" || lowText == "/exit" || lowText == "/text" || lowText == "q" {
			return VoiceSessionResult{Cancelled: true, ExitMode: true}
		}
		return VoiceSessionResult{Text: text, Submitted: true}
	}

	for {
		fmt.Printf("%s%s%s · [Enter] record · 'cancel' /text: ", th.Muted, activeEng.Name(), th.Reset)
		initInput, _ := reader.ReadString('\n')
		initTrimmed := strings.ToLower(strings.TrimSpace(initInput))
		if initTrimmed == "cancel" || initTrimmed == "exit" || initTrimmed == "/exit" || initTrimmed == "/text" || initTrimmed == "text" || initTrimmed == "q" || initTrimmed == "cancle" {
			fmt.Printf("%s[Exiting Voice Mode → returning to Text Mode]%s\n\n", th.Success, th.Reset)
			return VoiceSessionResult{Cancelled: true, ExitMode: true}
		}

		// If the engine supports live direct capture (e.g. Android Native SpeechRecognizer via Termux:API)
		if activeEng.HasLiveCapture() {
			recIndicator := NewVoiceIndicator("Listening for speech (Speak now - Android SpeechRecognizer)...")
			recIndicator.Start()

			transcribed, err := activeEng.LiveCapture(ctx, func(s string) {
				recIndicator.Update(s)
			})

			if err != nil {
				recIndicator.StopFailure("Voice capture failed")
				fmt.Printf("%sVoice capture error: %v%s\n", th.Error, err, th.Reset)
				fmt.Printf("\n%sTry recording again? (y/n):%s ", th.Warning, th.Reset)
				retryAns, _ := reader.ReadString('\n')
				if strings.ToLower(strings.TrimSpace(retryAns)) == "y" {
					continue
				}
				return VoiceSessionResult{Cancelled: true}
			}

			recIndicator.StopSuccess("Speech recognized successfully.")
			transcribed = strings.TrimSpace(transcribed)
			if transcribed == "" {
				fmt.Printf("%s[No speech recognized]%s\n", th.Warning, th.Reset)
				fmt.Printf("Try again? (y/n): ")
				retryAns, _ := reader.ReadString('\n')
				if strings.ToLower(strings.TrimSpace(retryAns)) == "y" {
					continue
				}
				return VoiceSessionResult{Cancelled: true}
			}

			return reviewAndSubmit(reader, th, transcribed)
		}

		// State: RECORDING (Audio file recording workflow)
		recIndicator := NewVoiceIndicator("Recording audio (Speak now - Press [ENTER] to stop | ESC to cancel)")
		recIndicator.Start()

		recSession, err := activeEng.StartRecording(ctx, nil)

		var transcribed string
		if err != nil {
			recIndicator.StopFailure("Failed to start recording")
			fmt.Printf("%sMicrophone unavailable: %v%s\n", th.Error, err, th.Reset)
			fmt.Println("Ensure Termux:API has microphone permissions granted in Android Settings.")
		} else {
			// Channel for stop/cancel key events
			keyChan := make(chan RawKey, 1)
			doneKeyListen := make(chan struct{})

			// Listen for keystrokes in non-blocking raw mode
			go ListenKeyForRecording(keyChan, doneKeyListen)

			var userKey RawKey
			select {
			case key := <-keyChan:
				userKey = key
			case <-ctx.Done():
				userKey = KeyEscape
			}

			// Signal keyboard listener to exit immediately and restore terminal
			close(doneKeyListen)

			// State: STOPPING - transition in-place without producing new line
			if userKey == KeyEscape || userKey == KeyCtrlC {
				recIndicator.Update("Cancelling recording...")
				_ = recSession.Stop()
				_ = os.Remove(recSession.AudioPath)
				recIndicator.StopFailure("Recording cancelled")
				return VoiceSessionResult{Cancelled: true}
			}

			recIndicator.Update("Stopping recording...")
			_ = recSession.Stop()

			// State: RECORDED (Validate file exists & has size)
			if valErr := voice.ValidateAudioFile(recSession.AudioPath); valErr != nil {
				recIndicator.StopFailure("Recording failed: " + valErr.Error())
				err = valErr
			} else {
				// State: TRANSCRIBING - transition in-place
				recIndicator.Update("Transcribing audio...")
				transcribed, err = activeEng.Transcribe(ctx, recSession.AudioPath, func(s string) {
					recIndicator.Update(s)
				})

				if err == nil {
					// State: COMPLETED
					recIndicator.StopSuccess("Transcription completed.")
					// Clean up temporary recording on success
					_ = os.Remove(recSession.AudioPath)
				} else {
					// State: FAILED (preserve recording file for debugging)
					recIndicator.StopFailure("Transcription failed")
					fmt.Printf("%sTranscription error: %v%s\n", th.Error, err, th.Reset)
					fmt.Printf("%sYour recording has been preserved at: %s%s\n", th.Muted, recSession.AudioPath, th.Reset)
				}
			}
		}

		if err != nil {
			fmt.Printf("\n%sTry recording again? (y/n):%s ", th.Warning, th.Reset)
			retryAns, _ := reader.ReadString('\n')
			if strings.ToLower(strings.TrimSpace(retryAns)) == "y" {
				continue
			}
			return VoiceSessionResult{Cancelled: true}
		}

		transcribed = strings.TrimSpace(transcribed)
		if transcribed == "" {
			fmt.Printf("%s[No speech detected in audio]%s\n", th.Warning, th.Reset)
			fmt.Printf("Record again? (y/n): ")
			retryAns, _ := reader.ReadString('\n')
			if strings.ToLower(strings.TrimSpace(retryAns)) == "y" {
				continue
			}
			return VoiceSessionResult{Cancelled: true}
		}

		res := reviewAndSubmit(reader, th, transcribed)
		if res.Cancelled && res.Text == "__RECORD_AGAIN__" {
			continue
		}
		return res
	}
}

func reviewAndSubmit(reader *bufio.Reader, th theme.Theme, transcribed string) VoiceSessionResult {
	fmt.Printf("\n%s\"%s\"%s\n\n", th.Text, transcribed, th.Reset)

	reviewOpts := []string{
		"Submit",
		"Edit",
		"Record again",
		"Cancel (return to text mode)",
	}

	choice := SelectInteractiveWithTheme("Transcription:", reviewOpts)

	switch choice {
	case 0:
		return VoiceSessionResult{Text: transcribed, Submitted: true}

	case 1:
		fmt.Printf("%s> %s", th.Primary, th.Reset)
		edited, _ := reader.ReadString('\n')
		edited = strings.TrimSpace(edited)
		if edited == "" {
			edited = transcribed
		}
		return VoiceSessionResult{Text: edited, Submitted: true}

	case 2:
		return VoiceSessionResult{Cancelled: true, Text: "__RECORD_AGAIN__"}

	default:
		return VoiceSessionResult{Cancelled: true, ExitMode: true}
	}
}
