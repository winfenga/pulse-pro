//go:build ignore

// m10-cgotest：cgo 回调传参类型探针（void* 返回 / 函数指针变量 / export 函数引用）。
package main

/*
#cgo pkg-config: gtk+-3.0
#include <gtk/gtk.h>

static void *pb0(void) { return (void *)0; }
static void (*pb1)(void) = (void (*)(void))0;
*/
import "C"

import "fmt"

func main() {
	// 故意错配暴露真实类型
	var a [0]int = C.pb0() // 期望报 C.pb0 返回类型
	var b [0]int = C.pb1   // 期望报 C.pb1 变量类型
	_ = a
	_ = b
	fmt.Println("CGOTEST_OK")
}
