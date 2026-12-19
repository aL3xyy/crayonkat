package update

// The public halves of the two release keys. They can check a signature but
// never make one, so they're safe to publish. The private halves are never in
// a repo: the release key is on the laptop that publishes, the spare is kept
// somewhere else, each with its own password.
const (
	releaseKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAMva2VchPSaBC9YjEs7DsvkDS1DXK/Sems6W8qm67ln crayonkat release"
	spareKey   = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIKIz7iM0s0xzGG8yceLSy8he9as3wsVbzgZNEMM3B20u crayonkat spare"
)

var trustedKeys = []string{releaseKey, spareKey}
