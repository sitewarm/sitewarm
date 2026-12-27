module github.com/sitewarm/sitewarm

go 1.26.0

require (
	github.com/andybalholm/brotli v1.3.0
	github.com/klauspost/compress v1.21.0
	github.com/spf13/cobra v1.10.2
	golang.org/x/net v0.65.0
)

require (
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/spf13/pflag v1.0.9 // indirect
)

retract v1.1.0 // tagged on the wrong commit; use v1.1.1
