package music

type Gapless struct {
	Delay, Padding int
	Samples        uint64
}

type Tags struct {
	Title, Artist, Album, Genre                       string
	Size, Duration, Number, Disc, Year, Bitrate, Rate int
	VBR                                               bool
	Gapless                                           Gapless
}

type Track struct {
	Path           string
	MissingArtwork bool
	Tags
}
