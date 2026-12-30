package types

// UserProfile 用户资料
type UserProfile struct {
	// 用户 ID
	ID string `json:"id"`
	// 邮箱
	Email string `json:"email"`
	// 昵称
	Nickname string `json:"nickname"`
	// 头像 URL
	Avatar string `json:"avatar,omitempty"`
	// 个人简介
	Bio string `json:"bio,omitempty"`
	// 账号状态
	Status string `json:"status"`
	// 邮箱是否验证
	EmailVerified bool `json:"email_verified"`
	// 偏好设置
	Preferences UserPreferences `json:"preferences"`
	// 创建时间
	CreatedAt string `json:"created_at"`
	// 更新时间
	UpdatedAt string `json:"updated_at"`
}

// UserPreferences 用户偏好
type UserPreferences struct {
	// 感兴趣的分类
	InterestedCategories []string `json:"interested_categories,omitempty"`
	// 关注的职业
	FollowedProfessions []string `json:"followed_professions,omitempty"`
	// 邮件通知设置
	EmailNotifications EmailNotificationSettings `json:"email_notifications"`
	// 主题
	Theme string `json:"theme,omitempty"`
	// 语言
	Language string `json:"language,omitempty"`
}

// EmailNotificationSettings 邮件通知设置
// 只加 optional、不加 omitempty：optional 对 encoding/json 是惰性的
// （json 包只认 omitempty/string），所以响应序列化行为完全不变；
// 但对 go-zero 的 core/mapping 是必须的 —— 嵌套结构缺字段同样会报 "is not set"。
type EmailNotificationSettings struct {
	// 系统更新通知
	SystemUpdate bool `json:"system_update,optional"`
	// 新内容推送（站内通知）
	NewContent bool `json:"new_content,optional"`
	// 周报（已停用，保留字段兼容）
	WeeklyDigest bool `json:"weekly_digest,optional"`
	// 每日汇总邮件（每天最多一封，内容为前一天的文章）
	DailyDigest bool `json:"daily_digest,optional"`
}

// UpdateUserProfileRequest 更新用户资料请求
// 注意：go-zero 的 httpx.Parse 走 core/mapping，请求体里缺任何没有 optional
// 标记的字段都会报错（omitempty 不算）。这是「部分更新」语义的请求体，
// 所以每个字段都必须显式标 optional。
type UpdateUserProfileRequest struct {
	// 昵称
	Nickname string `json:"nickname,omitempty,optional"`
	// 头像 URL
	Avatar string `json:"avatar,omitempty,optional"`
	// 个人简介
	Bio string `json:"bio,omitempty,optional"`
}

// UpdateUserPreferencesRequest 更新用户偏好请求
// 同上：部分更新语义，所有字段都要标 optional。
type UpdateUserPreferencesRequest struct {
	// 感兴趣的分类
	InterestedCategories []string `json:"interested_categories,omitempty,optional"`
	// 关注的职业
	FollowedProfessions []string `json:"followed_professions,omitempty,optional"`
	// 邮件通知设置
	EmailNotifications *EmailNotificationSettings `json:"email_notifications,omitempty,optional"`
	// 主题
	Theme string `json:"theme,omitempty,optional"`
	// 语言
	Language string `json:"language,omitempty,optional"`
}

// ChangePasswordRequest 修改密码请求
type ChangePasswordRequest struct {
	// 旧密码
	OldPassword string `json:"old_password"`
	// 新密码
	NewPassword string `json:"new_password"`
}
