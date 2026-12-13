module keeper

go 1.24

require (
	github.com/wailsapp/go-webview2 v1.0.0
	golang.org/x/sys v0.27.0
)

require github.com/jchv/go-winloader v0.0.0 // indirect

replace (
	github.com/jchv/go-winloader => ./third_party/go-winloader
	github.com/wailsapp/go-webview2 => ./third_party/go-webview2
	golang.org/x/sys => ./third_party/sys
)
