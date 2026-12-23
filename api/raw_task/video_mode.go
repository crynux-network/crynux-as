package raw_task

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Media payloads can be large. Only presence, reference types and the animation
// mode are needed after schema validation.
type mediaPresence bool

func (p *mediaPresence) UnmarshalJSON(raw []byte) error {
	*p = string(raw) != "null"
	return nil
}

type videoConditions struct {
	Prompt     string        `json:"prompt"`
	Image      mediaPresence `json:"image"`
	LastImage  mediaPresence `json:"last_image"`
	Video      mediaPresence `json:"video"`
	Mask       mediaPresence `json:"mask_video"`
	Audio      mediaPresence `json:"audio"`
	Keyframes  []struct{}    `json:"keyframes"`
	References []struct {
		Type string `json:"type"`
	} `json:"references"`
	Animate *struct {
		Mode       string        `json:"mode"`
		Background mediaPresence `json:"background_video"`
	} `json:"animate"`
}

// Match VideoTaskArgs._validate_video_args and derive_video_input_mode in sd-task.
func videoInputMode(raw string) (string, error) {
	var a videoConditions
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		return "", err
	}
	if len(a.Keyframes) > 0 && (a.Image || a.LastImage) {
		return "", errors.New("keyframes must not be combined with image or last_image")
	}
	if a.Mask && !a.Video && a.Animate == nil {
		return "", errors.New("mask_video requires video or animate")
	}
	if a.Animate != nil && a.Animate.Mode == "replace" && (!a.Animate.Background || !a.Mask) {
		return "", errors.New("replace requires animate.background_video and mask_video")
	}
	if a.Audio && !a.Image && len(a.References) == 0 {
		return "", errors.New("audio requires image or references")
	}
	if len(a.References) > 0 {
		visual := false
		for _, ref := range a.References {
			if ref.Type == "image" || ref.Type == "video" {
				visual = true
				break
			}
		}
		if !visual {
			return "", errors.New("references require an image or video")
		}
	}
	switch {
	case a.Animate != nil:
		return "animate", nil
	case bool(a.Video):
		return "v2v", nil
	case len(a.References) > 0:
		return "r2v", nil
	case len(a.Keyframes) > 0:
		return "keyframes", nil
	case bool(a.LastImage):
		return "flf2v", nil
	case bool(a.Audio):
		return "a2v", nil
	case bool(a.Image):
		return "i2v", nil
	case strings.TrimSpace(a.Prompt) != "":
		return "t2v", nil
	default:
		return "", errors.New("prompt or conditioning media is required")
	}
}

func validateVideoMode(model, raw string, allowed []string) error {
	mode, err := videoInputMode(raw)
	if err != nil {
		return err
	}
	if len(allowed) > 0 && !slices.Contains(allowed, mode) {
		return fmt.Errorf("model %s does not support %s (supported: %s)", model, mode, strings.Join(allowed, ", "))
	}
	return nil
}
