//go:build !windows

package hookfiles

// linkRows are the rows whose hooks folder holds a link, as pre-push or beside it: any account may
// make a link here.
func linkRows() []row {
	return []row{
		{"pre-push a link", plant{links: []string{hook}}, []string{hook + " (link)"}},
		{"another name a link", plant{files: []string{hook}, links: []string{"post-merge"}}, []string{"post-merge (link)"}},
	}
}
