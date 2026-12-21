package update

// Image is the release page naming version. Pica publishes GitHub
// release assets, not a first-party container image, so a container
// must be updated by replacing it with the release asset it was built
// from; no image repository is invented here.
func Image(version string) string {
	return ReleasePage(version)
}
