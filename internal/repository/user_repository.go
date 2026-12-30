package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"hot-ai-backend/internal/database"
	"hot-ai-backend/internal/models"

	"gorm.io/gorm"
)

// UserRepository 用户仓储接口
type UserRepository interface {
	// 基础 CRUD
	Create(ctx context.Context, user *models.User) error
	GetByID(ctx context.Context, id string) (*models.User, error)
	GetByEmail(ctx context.Context, email string) (*models.User, error)
	Update(ctx context.Context, user *models.User) error
	Delete(ctx context.Context, id string) error

	// 查询
	FindUsers(ctx context.Context, offset, limit int, status *models.UserStatus) ([]*models.User, int64, error)
	// FindSubscribers 查找开启了某个邮件通知开关的活跃用户（按 ID 分页扫）
	FindSubscribers(ctx context.Context, channel string, afterID string, limit int) ([]models.User, error)
	UpdateLastLogin(ctx context.Context, id, ip string) error
	GetUserCount() (int64, error)

	// 角色管理
	AddRole(ctx context.Context, userID, roleID string) error
	RemoveRole(ctx context.Context, userID, roleID string) error
	GetUserRoles(ctx context.Context, userID string) ([]*models.Role, error)

	// 权限查询
	GetUserPermissions(ctx context.Context, userID string) ([]*models.Permission, error)
	HasPermission(ctx context.Context, userID, permissionName string) (bool, error)

	// 管理后台方法
	GetUsers(page, pageSize int, role, status string) ([]models.User, int64, error)
	GetUserByID(id string) (*models.User, error)
	UpdateUserStatus(id string, status models.UserStatus) error
	UpdateUserRole(userID string, role string) error
	CreateAdminLog(log *models.AdminOperationLog) error
	GetAdminLogs(targetUserID string, page, pageSize int) ([]models.AdminOperationLog, int64, error)
	CreateUser(user *models.User) error
	UpdatePassword(userID string, passwordHash string) error
}

type userRepository struct {
	db *gorm.DB
}

// NewUserRepository 创建用户仓储实例
func NewUserRepository() UserRepository {
	return &userRepository{
		db: database.GetDB(),
	}
}

// Create 创建用户
func (r *userRepository) Create(ctx context.Context, user *models.User) error {
	return r.db.WithContext(ctx).Create(user).Error
}

// GetByID 根据 ID 获取用户
func (r *userRepository) GetByID(ctx context.Context, id string) (*models.User, error) {
	var user models.User
	err := r.db.WithContext(ctx).First(&user, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &user, nil
}

// GetByEmail 根据邮箱获取用户
func (r *userRepository) GetByEmail(ctx context.Context, email string) (*models.User, error) {
	var user models.User
	err := r.db.WithContext(ctx).Where("email = ?", email).First(&user).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &user, nil
}

// Update 更新用户
func (r *userRepository) Update(ctx context.Context, user *models.User) error {
	return r.db.WithContext(ctx).Save(user).Error
}

// Delete 删除用户
func (r *userRepository) Delete(ctx context.Context, id string) error {
	return r.db.WithContext(ctx).Delete(&models.User{}, id).Error
}

// FindUsers 查询用户列表
func (r *userRepository) FindUsers(ctx context.Context, offset, limit int, status *models.UserStatus) ([]*models.User, int64, error) {
	var users []*models.User
	var total int64

	query := r.db.WithContext(ctx).Model(&models.User{})

	if status != nil {
		query = query.Where("status = ?", *status)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if total == 0 {
		return users, 0, nil
	}

	err := query.Offset(offset).Limit(limit).Order("created_at DESC").Find(&users).Error
	return users, total, err
}

// UpdateLastLogin 更新最后登录信息
func (r *userRepository) UpdateLastLogin(ctx context.Context, id, ip string) error {
	now := time.Now()
	return r.db.WithContext(ctx).Model(&models.User{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"last_login_at": now,
			"last_login_ip": ip,
		}).Error
}

// AddRole 为用户添加角色
func (r *userRepository) AddRole(ctx context.Context, userID, roleID string) error {
	userRole := &models.UserRole{
		UserID: userID,
		RoleID: roleID,
	}
	return r.db.WithContext(ctx).Create(userRole).Error
}

// RemoveRole 移除用户角色
func (r *userRepository) RemoveRole(ctx context.Context, userID, roleID string) error {
	return r.db.WithContext(ctx).Delete(&models.UserRole{}, "user_id = ? AND role_id = ?", userID, roleID).Error
}

// GetUserRoles 获取用户角色列表
func (r *userRepository) GetUserRoles(ctx context.Context, userID string) ([]*models.Role, error) {
	var roles []*models.Role
	err := r.db.WithContext(ctx).
		Table("roles").
		Joins("JOIN user_roles ON roles.id = user_roles.role_id").
		Where("user_roles.user_id = ?", userID).
		Find(&roles).Error
	return roles, err
}

// GetUserPermissions 获取用户权限列表
func (r *userRepository) GetUserPermissions(ctx context.Context, userID string) ([]*models.Permission, error) {
	var permissions []*models.Permission
	err := r.db.WithContext(ctx).
		Table("permissions").
		Joins("JOIN role_permissions ON permissions.id = role_permissions.permission_id").
		Joins("JOIN user_roles ON role_permissions.role_id = user_roles.role_id").
		Where("user_roles.user_id = ?", userID).
		Group("permissions.id").
		Find(&permissions).Error
	return permissions, err
}

// HasPermission 检查用户是否有指定权限
func (r *userRepository) HasPermission(ctx context.Context, userID, permissionName string) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Table("permissions").
		Joins("JOIN role_permissions ON permissions.id = role_permissions.permission_id").
		Joins("JOIN user_roles ON role_permissions.role_id = user_roles.role_id").
		Where("user_roles.user_id = ? AND permissions.name = ?", userID, permissionName).
		Count(&count).Error
	return count > 0, err
}

// GetUserCount 获取用户总数
func (r *userRepository) GetUserCount() (int64, error) {
	var total int64
	if err := r.db.Model(&models.User{}).Where("status = ?", models.UserStatusActive).Count(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}

// FindSubscribers 查找开启了某个邮件通知开关的活跃用户（按 ID 分页扫）。
//
// channel 取值：new_content / weekly_digest / system_update / daily_digest
//
// 实现要点：
//   - preferences 是 JSON 列，用 JSON_UNQUOTE(JSON_EXTRACT(...)) 取值判断开关。
//     为什么不直接写 JSON_EXTRACT(...) = true：
//     MySQL 里 JSON_EXTRACT 返回 JSON 值，跟 true 比较没问题；
//     但 MariaDB（生产库是 MariaDB 11.8）的 JSON 是 LONGTEXT 的别名，
//     JSON_EXTRACT 返回的是字符串 'true'，跟布尔 true 比较会得到 false
//     —— 那样会一个人都选不出来。JSON_UNQUOTE 在两边都返回字符串 'true'，
//     再跟字符串 'true' 比，行为一致。
//   - 开关缺失等同于关闭：JSON_EXTRACT 返回 NULL，条件不成立。
//     ⚠️ 但 daily_digest 是例外 —— 见 dailyDigestSubscriberCondition。
//   - 不按 email_verified 过滤：邮箱验证链路是半成品
//     （AuthService.SendVerificationEmail 只打日志不发信），
//     该字段大面积为 false，拿它当过滤条件会一个人都选不出来。
//   - 必须分页扫（每页 500）而不是一次全量 —— 订阅者多了以后
//     全量查询会把内存和连接都吃满。
func (r *userRepository) FindSubscribers(ctx context.Context, channel string, afterID string, limit int) ([]models.User, error) {
	var users []models.User

	// 条件是拼进 SQL 字面量的，不能用 ? 占位符
	// （? 在 JSON 路径里会被当成绑定参数占位符）。所以先做白名单映射，
	// 保证拼进去的永远是固定字面量之一。
	condition, ok := subscriberConditions[channel]
	if !ok {
		return nil, fmt.Errorf("unsupported notification channel: %q", channel)
	}

	query := r.db.WithContext(ctx).Model(&models.User{}).
		Where("status = ?", models.UserStatusActive).
		Where("email IS NOT NULL AND email <> ''").
		Where(condition).
		Order("id ASC")

	if afterID != "" {
		query = query.Where("id > ?", afterID)
	}
	if limit <= 0 || limit > 500 {
		limit = 500
	}

	err := query.Limit(limit).Find(&users).Error
	return users, err
}

// subscriberConditions 邮件通知开关 → users.preferences 上的 SQL 判定条件白名单。
//
// 只允许这些固定字面量进 SQL（防注入）。
var subscriberConditions = map[string]string{
	"new_content":   "JSON_UNQUOTE(JSON_EXTRACT(preferences, '$.email_notifications.new_content')) = 'true'",
	"weekly_digest": "JSON_UNQUOTE(JSON_EXTRACT(preferences, '$.email_notifications.weekly_digest')) = 'true'",
	"system_update": "JSON_UNQUOTE(JSON_EXTRACT(preferences, '$.email_notifications.system_update')) = 'true'",
	// daily_digest：见 dailyDigestSubscriberCondition 的注释。
	"daily_digest": dailyDigestSubscriberCondition,
	// daily_digest_legacy：回退链多带上 new_content（见 legacyDailyDigestSubscriberCondition）。
	"daily_digest_legacy": legacyDailyDigestSubscriberCondition,
}

// dailyDigestSubscriberCondition daily_digest 开关的 SQL 判定条件。
//
// daily_digest 是后加的开关，存量用户的 preferences JSON 里根本没有这个键。
// 如果只判 daily_digest = 'true'，存量用户会被静默当成「没订阅」——
// 那些之前勾了 weekly_digest 的人会突然收不到邮件了。
//
// 所以口径是：
//
//	daily_digest 显式为 true        → 订阅
//	daily_digest 缺失（键不存在）    → 回退到 weekly_digest 的值
//	daily_digest 显式为 false       → 不订阅（用户明确关掉了，不回退）
//
// 「缺失」用 JSON_EXTRACT(...) IS NULL 判定：
// 路径不存在时 MySQL/MariaDB 都返回 SQL NULL；
// 而值是 JSON null 时返回的是 JSON null（不是 SQL NULL），
// 但我们写回时用 omitempty 保证不会产生 JSON null（见 models.EmailNotificationSettings）。
const dailyDigestSubscriberCondition = `(JSON_UNQUOTE(JSON_EXTRACT(preferences, '$.email_notifications.daily_digest')) = 'true'` +
	` OR (JSON_EXTRACT(preferences, '$.email_notifications.daily_digest') IS NULL` +
	` AND JSON_UNQUOTE(JSON_EXTRACT(preferences, '$.email_notifications.weekly_digest')) = 'true'))`

// legacyDailyDigestSubscriberCondition daily_digest 的「宽口径」判定条件。
//
// 与 dailyDigestSubscriberCondition 的唯一区别：回退链里多带上 new_content。
//
// 为什么需要它：改造前，邮件由 new_content（按小时发）与 weekly_digest（按周发）
// 两个开关控制。有些用户只勾了 new_content、没勾过 weekly_digest ——
// 按窄口径他们会「彻底收不到邮件」（邮件停了、汇总也没开）。
//
// 这个口径只在 daily-digest 显式配置开启时使用（默认关闭），
// 避免把「只想要站内通知」的用户拉进邮件收件人名单。
const legacyDailyDigestSubscriberCondition = `(JSON_UNQUOTE(JSON_EXTRACT(preferences, '$.email_notifications.daily_digest')) = 'true'` +
	` OR (JSON_EXTRACT(preferences, '$.email_notifications.daily_digest') IS NULL` +
	` AND (JSON_UNQUOTE(JSON_EXTRACT(preferences, '$.email_notifications.weekly_digest')) = 'true'` +
	` OR JSON_UNQUOTE(JSON_EXTRACT(preferences, '$.email_notifications.new_content')) = 'true')))`

// GetUsers 获取用户列表（分页、筛选）
func (r *userRepository) GetUsers(page, pageSize int, role, status string) ([]models.User, int64, error) {
	var users []models.User
	var total int64

	query := r.db.Model(&models.User{})

	// 角色筛选 - 需要 JOIN user_roles 和 roles 表
	if role != "" && role != "all" {
		query = query.
			Joins("JOIN user_roles ON users.id = user_roles.user_id").
			Joins("JOIN roles ON user_roles.role_id = roles.id").
			Where("roles.name = ?", role)
	}

	// 状态筛选
	if status != "" && status != "all" {
		query = query.Where("users.status = ?", status)
	}

	// 获取总数
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if total == 0 {
		return users, 0, nil
	}

	// 分页查询
	offset := (page - 1) * pageSize
	err := query.Offset(offset).Limit(pageSize).Order("users.created_at DESC").Find(&users).Error
	return users, total, err
}

// GetUserByID 根据ID获取用户
func (r *userRepository) GetUserByID(id string) (*models.User, error) {
	var user models.User
	err := r.db.First(&user, "id = ?", id).Error
	if err != nil {
		return nil, err
	}
	return &user, nil
}

// UpdateUserStatus 更新用户状态 (active -> inactive/banned, or vice versa)
func (r *userRepository) UpdateUserStatus(id string, status models.UserStatus) error {
	return r.db.Model(&models.User{}).Where("id = ?", id).Update("status", status).Error
}

// UpdateUserRole 更新用户角色 (需要操作 user_roles 表)
// role: "admin" 或 "user"
func (r *userRepository) UpdateUserRole(userID string, role string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		// 先删除用户的所有角色
		if err := tx.Delete(&models.UserRole{}, "user_id = ?", userID).Error; err != nil {
			return err
		}

		// 如果不是空角色，则添加新角色
		if role != "" {
			// 查询角色ID
			var roleRecord models.Role
			if err := tx.Where("name = ?", role).First(&roleRecord).Error; err != nil {
				return err
			}

			// 添加新角色
			userRole := &models.UserRole{
				UserID: userID,
				RoleID: roleRecord.ID,
			}
			if err := tx.Create(userRole).Error; err != nil {
				return err
			}
		}

		return nil
	})
}

// CreateAdminLog 创建管理操作日志
func (r *userRepository) CreateAdminLog(log *models.AdminOperationLog) error {
	return r.db.Create(log).Error
}

// GetAdminLogs 获取操作日志
func (r *userRepository) GetAdminLogs(targetUserID string, page, pageSize int) ([]models.AdminOperationLog, int64, error) {
	var logs []models.AdminOperationLog
	var total int64

	query := r.db.Model(&models.AdminOperationLog{})

	if targetUserID != "" {
		query = query.Where("target_user_id = ?", targetUserID)
	}

	// 获取总数
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if total == 0 {
		return logs, 0, nil
	}

	// 分页查询
	offset := (page - 1) * pageSize
	err := query.Offset(offset).Limit(pageSize).Order("created_at DESC").Find(&logs).Error
	return logs, total, err
}

// CreateUser 创建用户
func (r *userRepository) CreateUser(user *models.User) error {
	return r.db.Create(user).Error
}

// UpdatePassword 更新密码
func (r *userRepository) UpdatePassword(userID string, passwordHash string) error {
	return r.db.Model(&models.User{}).Where("id = ?", userID).Update("password_hash", passwordHash).Error
}
