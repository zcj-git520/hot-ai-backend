package service

import (
	"context"
	"reflect"
)

// UnsubscribeStore 退订名单（email_unsubscribes）的存取接口。
//
// 抽成接口有两个原因：
//   - 可测试：UserService / UnsubscribeService 的核心逻辑（开关合并、退订联动、
//     退订落库）都不该依赖真实数据库，用内存实现就能跑单测。
//   - 解耦：service 层不再直接依赖 repository 的具体类型。
//
// 实现方是 *repository.PushRepository（依赖注入，见 main.go 的 SetPushRepository）。
type UnsubscribeStore interface {
	// AddUnsubscribe 写一条退订记录（幂等：同一用户同一 scope 只有一行）
	AddUnsubscribe(ctx context.Context, userID, email, scope, tokenHash, source string) error
	// RemoveUnsubscribe 删掉退订记录（重新订阅）
	RemoveUnsubscribe(ctx context.Context, userID, scope string) error
	// IsUnsubscribed 判断用户是否在某个 scope 上已退订（scope=all 视为退订全部）
	IsUnsubscribed(ctx context.Context, userID, scope string) (bool, error)
}

// isNilUnsubscribeStore 判断一个接口值是否为「空」。
//
// 直接比 `s == nil` 是不够的：调用方传进来一个 **typed nil** 指针
// （比如 (*repository.PushRepository)(nil)）时，接口值本身不是 nil，
// 后面调用方法会 panic。用反射把指针类型的 nil 也认出来。
func isNilUnsubscribeStore(store UnsubscribeStore) bool {
	if store == nil {
		return true
	}
	v := reflect.ValueOf(store)
	switch v.Kind() {
	case reflect.Ptr, reflect.Interface, reflect.Map, reflect.Slice, reflect.Func:
		return v.IsNil()
	}
	return false
}
