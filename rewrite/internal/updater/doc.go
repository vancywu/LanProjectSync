// Package updater discovers, verifies, downloads, and installs signed
// LanProjectSync releases. Manifests are signed with Ed25519, every chunk is
// hashed, and the executable is replaced by a separate helper process.
package updater
