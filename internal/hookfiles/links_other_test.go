//go:build !windows

package hookfiles

// linkRows is the row whose hooks folder holds pre-push as a link: any account may make a link here.
func linkRows() []row {
	return []row{{"pre-push a link", plant{links: []string{hook}}, []string{hook + " (link)"}}}
}
