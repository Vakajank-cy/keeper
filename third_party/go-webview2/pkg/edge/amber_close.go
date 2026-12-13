//go:build windows

package edge

import "unsafe"

// Close shuts the WebView down (added for Amber, which opens and closes
// many windows).
func (i *ICoreWebView2Controller) Close() {
	i.vtbl.Close.Call(uintptr(unsafe.Pointer(i)))
}
