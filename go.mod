module greenlight

go 1.24

replace golang.org/x/sys => github.com/golang/sys v0.30.0

require (
	github.com/go-ole/go-ole v1.3.0
	github.com/jchv/go-webview2 v0.0.0-20260205173254-56598839c808
	github.com/moutend/go-wca v0.3.0
	golang.org/x/sys v0.10.0
)

require golang.org/x/text v0.22.0 // indirect

require (
	github.com/jchv/go-winloader v0.0.0-20250406163304-c1995be93bd1 // indirect
	golang.org/x/image v0.24.0
)

replace golang.org/x/image => github.com/golang/image v0.24.0

replace golang.org/x/text => github.com/golang/text v0.22.0
