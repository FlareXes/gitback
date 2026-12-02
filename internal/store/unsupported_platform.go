//go:build !linux

package store

// GitBack runs on Linux only: it relies on flock, statfs and terminal ioctls
// that differ between operating systems, and it is only tested there. Rather
// than fail deep inside some package with an unrelated message, any build for
// another system stops here, in the package everything else depends on. The
// undefined name below is the message: it appears in the compiler's output.
var _ = GitBack_supports_Linux_only__see_the_README
