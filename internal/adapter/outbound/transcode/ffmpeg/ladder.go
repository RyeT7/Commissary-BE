package ffmpeg

type Rung struct {
	Name      string
	Height    int
	VideoKbps int
	AudioKbps int
}

var DefaultLadder = []Rung{
	{Name: "240p", Height: 240, VideoKbps: 400, AudioKbps: 64},
	{Name: "360p", Height: 360, VideoKbps: 800, AudioKbps: 96},
	{Name: "480p", Height: 480, VideoKbps: 1400, AudioKbps: 128},
	{Name: "720p", Height: 720, VideoKbps: 2800, AudioKbps: 128},
	{Name: "1080p", Height: 1080, VideoKbps: 5000, AudioKbps: 192},
}

func SelectRungs(ladder []Rung, sourceHeight int) []Rung {
	if len(ladder) == 0 {
		return nil
	}
	if sourceHeight <= 0 {
		return []Rung{ladder[0]}
	}

	selected := make([]Rung, 0, len(ladder))
	for _, r := range ladder {
		if r.Height <= sourceHeight {
			selected = append(selected, r)
		}
	}
	if len(selected) == 0 {
		selected = append(selected, ladder[0])
	}
	return selected
}
