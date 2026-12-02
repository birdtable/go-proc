//go:build !windows

package hookfiles

// linkRows are the rows whose hooks folder holds pre-push or pre-push-tier as a link: any account may
// make a link here.
func linkRows() []row {
	return []row{
		{"pre-push a link", plant{files: []string{tier}, links: []string{hook}}, []string{hook + " (link)"}},
		{"pre-push-tier a link", plant{files: []string{hook}, links: []string{tier}}, []string{tier + " (link)"}},
	}
}
