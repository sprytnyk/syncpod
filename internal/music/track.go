package music

type Tags struct {
	Title, Artist, Album, Genre                       string
	Size, Duration, Number, Disc, Year, Bitrate, Rate int
	VBR                                               bool
}

type Track struct {
	Path string
	Tags
}
