//go:build darwin || linux

package memory

// unread records that the system did not give field, and why.
func (r *Reading) unread(field string, why error) {
	r.Unread = append(r.Unread, field+": "+why.Error())
}
