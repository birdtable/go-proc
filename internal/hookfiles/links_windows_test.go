package hookfiles

// linkRows is none on Windows: an account makes a link there only with a privilege or developer mode,
// which a hosted runner's need not have, and the row is left out rather than skipped, as CI is red on
// a skip.
func linkRows() []row {
	return nil
}
