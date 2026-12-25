//go:build ignore

package main

/*
#cgo pkg-config: gtk+-3.0
#include <gtk/gtk.h>
*/
import "C"

import (
	"fmt"
	"unsafe"
)

func main() {
	var a C.gpointer = C.gpointer(uintptr(0))
	var b C.gpointer = unsafe.Pointer(nil)
	var c C.gpointer = unsafe.Pointer(fmt.Sprint)
	fmt.Println(a, b, c)
}
