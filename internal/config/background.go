package config

import (
	"fmt"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Background is an optional page background image. It accepts either a URL
// string or an object with the same fields as gethomepage.
type Background struct {
	Image      string  `yaml:"image"`
	Blur       *string `yaml:"blur"`
	Saturate   *int    `yaml:"saturate"`
	Brightness *int    `yaml:"brightness"`
	// Opacity is how much of the image shows, from 0 to 100. The theme
	// colour is overlaid at 1 - opacity/100, matching gethomepage.
	Opacity *int `yaml:"opacity"`
}

// UnmarshalYAML accepts a plain image URL or the object form.
func (b *Background) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode {
		b.Image = strings.TrimSpace(value.Value)
		return nil
	}
	type raw Background
	var decoded raw
	if err := value.Decode(&decoded); err != nil {
		return err
	}
	*b = Background(decoded)
	b.Image = strings.TrimSpace(b.Image)
	if b.Blur != nil {
		blur := strings.TrimSpace(*b.Blur)
		b.Blur = &blur
	}
	return nil
}

// Enabled reports whether a background image should be rendered.
func (b *Background) Enabled() bool {
	return b != nil && b.Image != ""
}

// OverlayAlpha is the theme-colour overlay strength, from 0 to 1.
// Unset opacity leaves the image fully visible.
func (b *Background) OverlayAlpha() float64 {
	if b == nil || b.Opacity == nil {
		return 0
	}
	return 1 - float64(*b.Opacity)/100
}

// BackdropFilter is the CSS backdrop-filter value for the page content.
// Empty means no filter.
func (b *Background) BackdropFilter() string {
	if b == nil {
		return ""
	}
	var parts []string
	if b.Blur != nil {
		parts = append(parts, "blur("+blurRadius(*b.Blur)+")")
	}
	if b.Saturate != nil {
		parts = append(parts, "saturate("+strconv.Itoa(*b.Saturate)+"%)")
	}
	if b.Brightness != nil {
		parts = append(parts, "brightness("+strconv.Itoa(*b.Brightness)+"%)")
	}
	return strings.Join(parts, " ")
}

// CSSURL returns the image as a quoted CSS url() value.
func (b *Background) CSSURL() string {
	if b == nil {
		return ""
	}
	escaped := strings.ReplaceAll(b.Image, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `url("` + escaped + `")`
}

var (
	backgroundBlurs        = []string{"", "none", "sm", "md", "lg", "xl", "2xl", "3xl"}
	backgroundSaturates    = []int{0, 50, 100, 150, 200}
	backgroundBrightnesses = []int{0, 50, 75, 90, 95, 100, 105, 110, 125, 150, 200}
)

func blurRadius(blur string) string {
	switch blur {
	case "none":
		return "0"
	case "sm":
		return "4px"
	case "", "md":
		if blur == "md" {
			return "12px"
		}
		return "8px" // Tailwind's default backdrop-blur
	case "lg":
		return "16px"
	case "xl":
		return "24px"
	case "2xl":
		return "40px"
	case "3xl":
		return "64px"
	}
	return "0"
}

func validateBackground(bg *Background) error {
	if bg == nil {
		return nil
	}
	if bg.Image == "" {
		return fmt.Errorf("settings.background: image is required")
	}
	if err := validateBackgroundImage(bg.Image); err != nil {
		return fmt.Errorf("settings.background: %w", err)
	}
	if bg.Blur != nil && !slices.Contains(backgroundBlurs, *bg.Blur) {
		return fmt.Errorf("settings.background.blur %q must be a Tailwind backdrop-blur size such as sm, md or xl", *bg.Blur)
	}
	if bg.Saturate != nil && !slices.Contains(backgroundSaturates, *bg.Saturate) {
		return fmt.Errorf("settings.background.saturate %d must be one of 0, 50, 100, 150, 200", *bg.Saturate)
	}
	if bg.Brightness != nil && !slices.Contains(backgroundBrightnesses, *bg.Brightness) {
		return fmt.Errorf("settings.background.brightness %d is not a Tailwind backdrop-brightness value", *bg.Brightness)
	}
	if bg.Opacity != nil && (*bg.Opacity < 0 || *bg.Opacity > 100) {
		return fmt.Errorf("settings.background.opacity must be between 0 and 100, got %d", *bg.Opacity)
	}
	return nil
}

// validateBackgroundImage allows http(s) URLs and local paths, matching gethomepage.
func validateBackgroundImage(raw string) error {
	if strings.HasPrefix(raw, "//") {
		return fmt.Errorf("image %q must use http or https, or a local path", raw)
	}
	if u, err := url.Parse(raw); err == nil && u.Scheme != "" {
		if u.Scheme != "http" && u.Scheme != "https" {
			return fmt.Errorf("image %q must use http or https", raw)
		}
		if u.Host == "" {
			return fmt.Errorf("image %q must include a host", raw)
		}
		if strings.ContainsAny(raw, " \t\n\r\"'\\") {
			return fmt.Errorf("image %q contains invalid characters", raw)
		}
		return nil
	}
	if strings.ContainsAny(raw, " \t\n\r\"'()\\") {
		return fmt.Errorf("image %q contains invalid characters", raw)
	}
	clean := path.Clean("/" + strings.TrimPrefix(raw, "/"))
	if strings.Contains(raw, "..") || clean == "/" {
		return fmt.Errorf("image %q is not a safe local path", raw)
	}
	return nil
}
