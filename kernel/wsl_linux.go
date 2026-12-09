package kernel

// wsl is whether the running kernel is one Microsoft built.
func wsl() (bool, error) {
	k, err := read()
	if err != nil {
		return false, err
	}
	return microsoft(k), nil
}
