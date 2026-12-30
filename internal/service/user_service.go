package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"hot-ai-backend/internal/models"
	"hot-ai-backend/internal/repository"
	"hot-ai-backend/internal/types"
	"hot-ai-backend/internal/utils/passwordutil"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"
)

// UserService 用户服务
type UserService struct {
	userRepo     repository.UserRepository
	favoriteRepo repository.FavoriteRepository
	// pushRepo 退订名单仓储。可为 nil —— 没注入时不做退订联动，
	// 偏好本身照常保存（退订联动是合规增强，不是偏好保存的前置条件）。
	pushRepo UnsubscribeStore
}

// NewUserService 创建用户服务实例
func NewUserService(userRepo repository.UserRepository, favoriteRepo repository.FavoriteRepository) *UserService {
	return &UserService{
		userRepo:     userRepo,
		favoriteRepo: favoriteRepo,
	}
}

// SetPushRepository 注入退订名单仓储（用于「关掉开关 → 写退订记录」的联动）。
//
// 用 setter 而不是改构造函数签名：UserService 在 admin-svc 与 auth-sec
// 两处被构造，改签名要动两个 main；而退订联动只在网关这一侧需要。
func (s *UserService) SetPushRepository(pushRepo UnsubscribeStore) {
	// 防呆：传进来一个 nil（或 typed nil）时不要把它塞进接口里 ——
	// 接口里装着 typed-nil，s.pushRepo != nil 依然为 true，后面调用会 panic。
	if isNilUnsubscribeStore(pushRepo) {
		s.pushRepo = nil
		return
	}
	s.pushRepo = pushRepo
}

// UserProfileRequest 用户资料请求
// optional 标记是必须的：go-zero 的 httpx.Parse 走 core/mapping，
// 请求体里缺任何没有 optional 标记的字段都会报错（omitempty 不算）。
// 本接口是「部分更新」语义，前端只发改的字段，所以全部字段都要 optional。
type UserProfileRequest struct {
	Nickname string `json:"nickname,omitempty,optional"`
	Avatar   string `json:"avatar,omitempty,optional"`
	Bio      string `json:"bio,omitempty,optional"`
}

// UserPreferencesRequest 偏好设置请求
// 同样是「部分更新」语义，所有字段都必须标 optional，否则前端只发改的字段会被拒。
type UserPreferencesRequest struct {
	InterestedCategories []string `json:"interested_categories,omitempty,optional"`
	FollowedProfessions  []string `json:"followed_professions,omitempty,optional"`
	// PrimaryProfession 主职业（单选）
	PrimaryProfession string `json:"primary_profession,omitempty,optional"`
	// SkillKeywords 技能关键词
	SkillKeywords []string `json:"skill_keywords,omitempty,optional"`
	// EmailNotifications 邮件通知开关（逐字段合并，见 EmailNotificationUpdate）
	EmailNotifications *EmailNotificationUpdate `json:"email_notifications,omitempty,optional"`
	Theme              string                   `json:"theme,omitempty,optional"`
	Language           string                   `json:"language,omitempty,optional"`
}

// EmailNotificationUpdate 邮件通知开关的部分更新。
//
// 为什么用 *bool 而不是 bool：
//
//	EmailNotificationSettings 里是三个裸 bool，「没传这个字段」和「显式传 false」
//	在裸 bool 里区分不了 —— 整体赋值时，前端只提交 new_content，
//	另外两个开关会被静默覆盖成 false。
//	改成指针后：nil = 本次不改，非 nil = 显式改成该值。
//
// 这也让「关掉某个开关 → 联动写退订记录」有了准确依据：
// 只有用户显式把某个开关置成 false，才写对应的退订记录。
type EmailNotificationUpdate struct {
	// SystemUpdate 系统更新通知
	SystemUpdate *bool `json:"system_update,omitempty,optional"`
	// NewContent 新内容推送
	NewContent *bool `json:"new_content,omitempty,optional"`
	// WeeklyDigest 每周汇总
	WeeklyDigest *bool `json:"weekly_digest,omitempty,optional"`
	// DailyDigest 每日汇总邮件（每天最多一封，内容为前一天的文章）
	//
	// 与 WeeklyDigest 各自独立：显式提交才改，没提交就不动。
	// 读侧的「缺失回退到 weekly_digest」在 models.EmailNotificationSettings 里实现。
	DailyDigest *bool `json:"daily_digest,omitempty,optional"`
}

// UserDetailResponse 用户详情响应
type UserDetailResponse struct {
	ID            string                 `json:"id"`
	Email         string                 `json:"email"`
	Nickname      string                 `json:"nickname"`
	Avatar        string                 `json:"avatar,omitempty"`
	Bio           string                 `json:"bio,omitempty"`
	Status        models.UserStatus      `json:"status"`
	EmailVerified bool                   `json:"email_verified"`
	Preferences   models.UserPreferences `json:"preferences"`
	CreatedAt     string                 `json:"created_at"`
	UpdatedAt     string                 `json:"updated_at"`
}

// ChangePasswordRequest 修改密码请求
type ChangePasswordRequest struct {
	OldPassword string `json:"old_password"`
	NewPassword string `json:"new_password"`
}

// effectivePreferences 把「daily_digest 缺失时回退到 weekly_digest」的规则
// 落到返回值上 —— 前端拿到的就是实际生效值，不用自己再推导一遍。
//
// 注意：这只是响应里的投影，不会写回数据库（写回只发生在 UpdateUserPreferences）。
// 所以存量用户的库里仍然是「daily_digest 缺失」，继续享受回退语义。
func effectivePreferences(p models.UserPreferences) models.UserPreferences {
	if p.EmailNotifications.DailyDigest == nil {
		enabled := p.EmailNotifications.WeeklyDigest
		p.EmailNotifications.DailyDigest = &enabled
	}
	return p
}

// GetUserProfile 获取用户资料
func (s *UserService) GetUserProfile(ctx context.Context, userID string) (*UserDetailResponse, error) {
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to get user: %w", err)
	}
	if user == nil {
		return nil, errors.New("user not found")
	}

	return &UserDetailResponse{
		ID:            user.ID,
		Email:         user.Email,
		Nickname:      user.Nickname,
		Avatar:        user.Avatar,
		Bio:           user.Bio,
		Status:        user.Status,
		EmailVerified: user.EmailVerified,
		Preferences:   effectivePreferences(user.Preferences),
		CreatedAt:     user.CreatedAt.Format("2006-01-02T15:04:05Z"),
		UpdatedAt:     user.UpdatedAt.Format("2006-01-02T15:04:05Z"),
	}, nil
}

// UpdateUserProfile 更新用户资料
func (s *UserService) UpdateUserProfile(ctx context.Context, userID string, req *UserProfileRequest) error {
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return fmt.Errorf("failed to get user: %w", err)
	}
	if user == nil {
		return errors.New("user not found")
	}

	// 更新字段
	if req.Nickname != "" {
		user.Nickname = req.Nickname
	}
	if req.Avatar != "" {
		user.Avatar = req.Avatar
	}
	if req.Bio != "" {
		user.Bio = req.Bio
	}

	return s.userRepo.Update(ctx, user)
}

// UpdateUserPreferences 更新用户偏好
func (s *UserService) UpdateUserPreferences(ctx context.Context, userID string, req *UserPreferencesRequest) error {
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return fmt.Errorf("failed to get user: %w", err)
	}
	if user == nil {
		return errors.New("user not found")
	}

	// 更新偏好设置
	if req.InterestedCategories != nil {
		user.Preferences.InterestedCategories = req.InterestedCategories
	}
	if req.FollowedProfessions != nil {
		user.Preferences.FollowedProfessions = req.FollowedProfessions
	}
	if req.PrimaryProfession != "" {
		user.Preferences.PrimaryProfession = req.PrimaryProfession
	}
	if req.SkillKeywords != nil {
		user.Preferences.SkillKeywords = req.SkillKeywords
	}
	if req.EmailNotifications != nil {
		// 逐字段合并：只有用户显式传了的字段才改。
		// 之前是整体赋值（user.Preferences.EmailNotifications = *req.EmailNotifications），
		// 前端只提交一个开关会把另外两个静默覆盖成 false。
		if req.EmailNotifications.SystemUpdate != nil {
			user.Preferences.EmailNotifications.SystemUpdate = *req.EmailNotifications.SystemUpdate
		}
		if req.EmailNotifications.NewContent != nil {
			user.Preferences.EmailNotifications.NewContent = *req.EmailNotifications.NewContent
		}
		if req.EmailNotifications.WeeklyDigest != nil {
			user.Preferences.EmailNotifications.WeeklyDigest = *req.EmailNotifications.WeeklyDigest
		}
		if req.EmailNotifications.DailyDigest != nil {
			// daily_digest 与 weekly_digest 各自独立：只有显式提交才写。
			// 写进去之后它就是「显式设置」，不再随 weekly_digest 变化。
			user.Preferences.EmailNotifications.SetDailyDigest(*req.EmailNotifications.DailyDigest)
		}
	}
	if req.Theme != "" {
		user.Preferences.Theme = req.Theme
	}
	if req.Language != "" {
		user.Preferences.Language = req.Language
	}

	if err := s.userRepo.Update(ctx, user); err != nil {
		return err
	}

	// 退订联动：用户显式关掉某个开关 → 写一条退订记录（合规事实，带时间戳与来源）；
	// 显式打开 → 删掉对应 scope 的退订记录（重新订阅）。
	//
	// 「以 email_unsubscribes 为准」：发送前查这张表，而不是只看 preferences。
	// 这样「退订后立即不再收」是硬保证，不会因为 preferences 与退订表不同步而漏发。
	//
	// 注意只在用户**显式**传了该字段时才动退订表 ——
	// 没传的字段不代表用户想退订。
	if req.EmailNotifications != nil && s.pushRepo != nil {
		if err := s.syncUnsubscribeRecords(ctx, user, req.EmailNotifications); err != nil {
			// 联动失败不影响偏好本身已经保存的事实，只记日志
			logx.Errorf("[user] 同步退订记录失败（user_id=%s）: %v", userID, err)
		}
	}

	return nil
}

// syncUnsubscribeRecords 按用户显式提交的开关值同步退订名单。
//
// 语义：
//   - 开关被显式置为 false → 写/更新该 scope 的退订记录（source=preference）
//   - 开关被显式置为 true  → 删掉该 scope 的退订记录（重新订阅）
//
// 只处理邮件渠道对应的 scope：new_content / weekly_digest / daily_digest / system_update。
func (s *UserService) syncUnsubscribeRecords(ctx context.Context, user *models.User, upd *EmailNotificationUpdate) error {
	type scopeBinding struct {
		value *bool
		scope string
	}
	bindings := []scopeBinding{
		{upd.NewContent, models.UnsubscribeScopeNewContent},
		{upd.WeeklyDigest, models.UnsubscribeScopeWeeklyDigest},
		{upd.DailyDigest, models.UnsubscribeScopeDailyDigest},
		{upd.SystemUpdate, models.UnsubscribeScopeSystemUpdate},
	}

	for _, b := range bindings {
		if b.value == nil {
			continue
		}
		if *b.value {
			// 重新订阅：删掉退订记录（没有记录时是 no-op）
			if err := s.pushRepo.RemoveUnsubscribe(ctx, user.ID, b.scope); err != nil {
				return fmt.Errorf("remove unsubscribe %s: %w", b.scope, err)
			}
			continue
		}
		// 关掉：写退订记录（幂等 —— 同一用户同一 scope 只有一行）
		if err := s.pushRepo.AddUnsubscribe(ctx, user.ID, user.Email, b.scope, "", "preference"); err != nil {
			return fmt.Errorf("add unsubscribe %s: %w", b.scope, err)
		}
	}
	return nil
}

// ChangePassword 修改密码
func (s *UserService) ChangePassword(ctx context.Context, userID string, req *ChangePasswordRequest) error {
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return fmt.Errorf("failed to get user: %w", err)
	}
	if user == nil {
		return errors.New("user not found")
	}

	// 验证原密码
	if !passwordutil.CheckPasswordHash(req.OldPassword, user.PasswordHash) {
		return errors.New("incorrect password")
	}

	// 密码强度校验
	if len(req.NewPassword) < 8 {
		return errors.New("password must be at least 8 characters")
	}

	// 加密新密码
	newPasswordHash, err := passwordutil.HashPassword(req.NewPassword)
	if err != nil {
		return fmt.Errorf("failed to hash password: %w", err)
	}

	user.PasswordHash = newPasswordHash
	return s.userRepo.Update(ctx, user)
}

// FavoriteService 收藏服务
type FavoriteService struct {
	favoriteRepo repository.FavoriteRepository
}

// NewFavoriteService 创建收藏服务实例
func NewFavoriteService(favoriteRepo repository.FavoriteRepository) *FavoriteService {
	return &FavoriteService{
		favoriteRepo: favoriteRepo,
	}
}

// CreateFavoriteRequest 创建收藏请求
// type / target_id / target_title 是必填的（openapi.yaml 的 required 列表）；
// 其余三个字段按接口契约是可选的，但 go-zero 的 httpx.Parse 只认 optional 标记，
// omitempty 不算数 —— 所以这里必须显式写 optional，否则只发必填字段的请求会被拒。
type CreateFavoriteRequest struct {
	Type          string   `json:"type"`
	TargetID      string   `json:"target_id"`
	TargetTitle   string   `json:"target_title"`
	TargetSummary string   `json:"target_summary,omitempty,optional"`
	Tags          []string `json:"tags,omitempty,optional"`
	Note          string   `json:"note,omitempty,optional"`
}

// FavoriteItemResponse 收藏项响应
type FavoriteItemResponse struct {
	ID            string   `json:"id"`
	Type          string   `json:"type"`
	TargetID      string   `json:"target_id"`
	TargetTitle   string   `json:"target_title"`
	TargetSummary string   `json:"target_summary,omitempty"`
	Tags          []string `json:"tags"`
	Note          string   `json:"note,omitempty"`
	CreatedAt     string   `json:"created_at"`
}

// FavoriteListResponse 收藏列表响应
type FavoriteListResponse struct {
	Items      []*FavoriteItemResponse   `json:"items"`
	Page       int64                     `json:"page"`
	PageSize   int64                     `json:"page_size"`
	Total      int64                     `json:"total"`
	TotalPages int64                     `json:"total_pages"`
	Stats      *repository.FavoriteStats `json:"stats"`
}

// CreateFavorite 创建收藏（幂等：同一用户已收藏同一 type+target_id 时直接返回已有行，不新增）
func (s *FavoriteService) CreateFavorite(ctx context.Context, userID string, req *CreateFavoriteRequest) (*models.Favorite, error) {
	// 检查是否已收藏
	existing, err := s.favoriteRepo.FindByTarget(ctx, userID, req.Type, req.TargetID)
	if err != nil {
		logx.WithContext(ctx).Errorf("CreateFavorite: find existing failed: %v", err)
		return nil, types.NewInternalServerError("internal server error")
	}
	if existing != nil {
		return existing, nil
	}

	favorite := &models.Favorite{
		ID:            uuid.New().String(),
		UserID:        userID,
		Type:          req.Type,
		TargetID:      req.TargetID,
		TargetTitle:   req.TargetTitle,
		TargetSummary: req.TargetSummary,
		Tags:          req.Tags,
		Note:          req.Note,
	}

	err = s.favoriteRepo.Create(ctx, favorite)
	if err != nil {
		logx.WithContext(ctx).Errorf("CreateFavorite: create failed: %v", err)
		return nil, types.NewInternalServerError("internal server error")
	}

	return favorite, nil
}

// DeleteFavorite 删除收藏（favoriteID 是 favorites 表主键）
// 不存在 → 404；他人收藏 → 403；其他内部错误 → 500（不泄露底层错误文本）。
func (s *FavoriteService) DeleteFavorite(ctx context.Context, userID, favoriteID string) error {
	favorite, err := s.favoriteRepo.GetByID(ctx, favoriteID)
	if err != nil {
		logx.WithContext(ctx).Errorf("DeleteFavorite: get favorite %s failed: %v", favoriteID, err)
		return types.NewInternalServerError("internal server error")
	}
	if favorite == nil {
		return types.NewNotFoundError("favorite not found")
	}

	// 验证所有权
	if favorite.UserID != userID {
		return types.NewForbiddenError("permission denied")
	}

	if err := s.favoriteRepo.Delete(ctx, favoriteID); err != nil {
		logx.WithContext(ctx).Errorf("DeleteFavorite: delete favorite %s failed: %v", favoriteID, err)
		return types.NewInternalServerError("internal server error")
	}
	return nil
}

// BatchDeleteFavorites 批量删除收藏
func (s *FavoriteService) BatchDeleteFavorites(ctx context.Context, userID string, ids []string) (int64, error) {
	// TODO: 验证所有权
	err := s.favoriteRepo.BatchDelete(ctx, ids)
	if err != nil {
		return 0, fmt.Errorf("failed to delete favorites: %w", err)
	}
	return int64(len(ids)), nil
}

// GetFavoriteList 获取收藏列表
// page/pageSize 由 handler 校验为正整数；page 超出总页数时返回空 items，total 不变。
func (s *FavoriteService) GetFavoriteList(ctx context.Context, userID string, page, pageSize int64, favType *string) (*FavoriteListResponse, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	var offset int64
	if page > 1 {
		// 防 int64 溢出：page 极大时 offset 取 MaxInt64（查询结果自然为空）
		if page-1 > math.MaxInt64/pageSize {
			offset = math.MaxInt64
		} else {
			offset = (page - 1) * pageSize
		}
	}

	items, total, err := s.favoriteRepo.ListByUserID(ctx, userID, int(offset), int(pageSize), favType)
	if err != nil {
		logx.WithContext(ctx).Errorf("GetFavoriteList: list failed: %v", err)
		return nil, types.NewInternalServerError("internal server error")
	}

	// 获取统计
	stats, err := s.favoriteRepo.GetStats(ctx, userID)
	if err != nil {
		logx.WithContext(ctx).Errorf("GetFavoriteList: stats failed: %v", err)
		return nil, types.NewInternalServerError("internal server error")
	}

	// 转换响应
	itemResponses := make([]*FavoriteItemResponse, len(items))
	for i, item := range items {
		itemResponses[i] = &FavoriteItemResponse{
			ID:            item.ID,
			Type:          item.Type,
			TargetID:      item.TargetID,
			TargetTitle:   item.TargetTitle,
			TargetSummary: item.TargetSummary,
			Tags:          item.Tags,
			Note:          item.Note,
			CreatedAt:     item.CreatedAt.Format("2006-01-02T15:04:05Z"),
		}
	}

	// total_pages = ceil(total / page_size)，用 div/mod 避免 total+pageSize-1 溢出
	totalPages := total / pageSize
	if total%pageSize != 0 {
		totalPages++
	}

	return &FavoriteListResponse{
		Items:      itemResponses,
		Page:       page,
		PageSize:   pageSize,
		Total:      total,
		TotalPages: totalPages,
		Stats:      stats,
	}, nil
}

// GetUserCount 获取用户总数
func (s *UserService) GetUserCount() (int64, error) {
	return s.userRepo.GetUserCount()
}

// GetUsersResponse 获取用户列表响应
type GetUsersResponse struct {
	Users      []UserResponse `json:"users"`
	Total      int64          `json:"total"`
	TotalPages int            `json:"total_pages"`
	Page       int            `json:"page"`
	PageSize   int            `json:"page_size"`
}

// UserResponse 用户响应
type UserResponse struct {
	ID        string `json:"id"`
	Username  string `json:"username"`
	Email     string `json:"email"`
	Role      string `json:"role"`   // "admin" | "user"
	Status    string `json:"status"` // "active" | "disabled"
	CreatedAt string `json:"created_at"`
	LastLogin string `json:"last_login,omitempty"`
}

// GetAdminLogsResponse 获取操作日志响应
type GetAdminLogsResponse struct {
	Logs       []AdminLogResponse `json:"logs"`
	Total      int64              `json:"total"`
	TotalPages int                `json:"total_pages"`
	Page       int                `json:"page"`
	PageSize   int                `json:"page_size"`
}

// AdminLogResponse 操作日志响应
type AdminLogResponse struct {
	ID        uint   `json:"id"`
	Action    string `json:"action"`
	Detail    string `json:"detail,omitempty"`
	AdminUser string `json:"admin_user,omitempty"`
	IP        string `json:"ip,omitempty"`
	CreatedAt string `json:"created_at"`
}

// GetUsers 获取用户列表（分页、筛选、搜索）
func (s *UserService) GetUsers(page, pageSize int, role, status, search string) (*GetUsersResponse, error) {
	// 设置默认值
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 12
	}

	users, total, err := s.userRepo.GetUsers(page, pageSize, role, status)
	if err != nil {
		return nil, err
	}

	// 获取用户角色信息
	userResponses := make([]UserResponse, 0, len(users))
	for _, user := range users {
		roles, err := s.userRepo.GetUserRoles(context.Background(), user.ID)
		if err != nil {
			return nil, err
		}

		// 取第一个角色作为用户的角色
		roleName := "user"
		if len(roles) > 0 {
			roleName = roles[0].Name
		}

		// 状态映射：inactive/banned -> disabled
		statusStr := string(user.Status)
		if user.Status == models.UserStatusInactive || user.Status == models.UserStatusBanned {
			statusStr = "disabled"
		}

		// 搜索过滤（nickname/email）
		if search != "" {
			found := false
			lowercaseSearch := strings.ToLower(search)
			if strings.Contains(strings.ToLower(user.Nickname), lowercaseSearch) {
				found = true
			}
			if strings.Contains(strings.ToLower(user.Email), lowercaseSearch) {
				found = true
			}
			if !found {
				continue
			}
		}

		var lastLogin string
		if user.LastLoginAt != nil {
			lastLogin = user.LastLoginAt.Format("2006-01-02T15:04:05Z")
		}

		userResponses = append(userResponses, UserResponse{
			ID:        user.ID,
			Username:  user.Nickname,
			Email:     user.Email,
			Role:      roleName,
			Status:    statusStr,
			CreatedAt: user.CreatedAt.Format("2006-01-02T15:04:05Z"),
			LastLogin: lastLogin,
		})
	}

	totalPages := int(total) / pageSize
	if int(total)%pageSize > 0 {
		totalPages++
	}

	return &GetUsersResponse{
		Users:      userResponses,
		Total:      total,
		TotalPages: totalPages,
		Page:       page,
		PageSize:   pageSize,
	}, nil
}

// GetUserByID 获取用户详情
func (s *UserService) GetUserByID(idStr string) (*UserResponse, error) {
	user, err := s.userRepo.GetUserByID(idStr)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, errors.New("user not found")
	}

	// 获取用户角色
	roles, err := s.userRepo.GetUserRoles(context.Background(), user.ID)
	if err != nil {
		return nil, err
	}

	roleName := "user"
	if len(roles) > 0 {
		roleName = roles[0].Name
	}

	// 状态映射：inactive/banned -> disabled
	statusStr := string(user.Status)
	if user.Status == models.UserStatusInactive || user.Status == models.UserStatusBanned {
		statusStr = "disabled"
	}

	var lastLogin string
	if user.LastLoginAt != nil {
		lastLogin = user.LastLoginAt.Format("2006-01-02T15:04:05Z")
	}

	return &UserResponse{
		ID:        user.ID,
		Username:  user.Nickname,
		Email:     user.Email,
		Role:      roleName,
		Status:    statusStr,
		CreatedAt: user.CreatedAt.Format("2006-01-02T15:04:05Z"),
		LastLogin: lastLogin,
	}, nil
}

// UpdateUserRole 更新用户角色
func (s *UserService) UpdateUserRole(idStr string, role string) error {
	// 验证角色值
	if role != "admin" && role != "user" && role != "" {
		return errors.New("invalid role: must be 'admin' or 'user'")
	}

	err := s.userRepo.UpdateUserRole(idStr, role)
	if err != nil {
		return err
	}

	// 记录操作日志
	adminLog := &models.AdminOperationLog{
		AdminUserID:  idStr, // 实际操作时需要从上下文获取当前管理员ID
		TargetUserID: idStr,
		Action:       "update_role",
		Detail:       "Changed role to " + role,
	}
	return s.userRepo.CreateAdminLog(adminLog)
}

// DisableUser 禁用用户 (active -> banned)
func (s *UserService) DisableUser(idStr string) error {
	err := s.userRepo.UpdateUserStatus(idStr, models.UserStatusBanned)
	if err != nil {
		return err
	}

	// 记录操作日志
	adminLog := &models.AdminOperationLog{
		AdminUserID:  idStr,
		TargetUserID: idStr,
		Action:       "disable_user",
		Detail:       "Disabled user",
	}
	return s.userRepo.CreateAdminLog(adminLog)
}

// EnableUser 启用用户 (banned -> active)
func (s *UserService) EnableUser(idStr string) error {
	err := s.userRepo.UpdateUserStatus(idStr, models.UserStatusActive)
	if err != nil {
		return err
	}

	// 记录操作日志
	adminLog := &models.AdminOperationLog{
		AdminUserID:  idStr,
		TargetUserID: idStr,
		Action:       "enable_user",
		Detail:       "Enabled user",
	}
	return s.userRepo.CreateAdminLog(adminLog)
}

// GetAdminLogs 获取操作日志
func (s *UserService) GetAdminLogs(userIDStr string, page, pageSize int) (*GetAdminLogsResponse, error) {
	// 设置默认值
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 12
	}

	logs, total, err := s.userRepo.GetAdminLogs(userIDStr, page, pageSize)
	if err != nil {
		return nil, err
	}

	logResponses := make([]AdminLogResponse, 0, len(logs))
	for _, log := range logs {
		// 获取管理员用户名
		adminUser := ""
		if log.AdminUserID != "" {
			adminUser = log.AdminUserID
		}

		logResponses = append(logResponses, AdminLogResponse{
			ID:        log.ID,
			Action:    log.Action,
			Detail:    log.Detail,
			AdminUser: adminUser,
			IP:        log.IP,
			CreatedAt: log.CreatedAt.Format("2006-01-02T15:04:05Z"),
		})
	}

	totalPages := int(total) / pageSize
	if int(total)%pageSize > 0 {
		totalPages++
	}

	return &GetAdminLogsResponse{
		Logs:       logResponses,
		Total:      total,
		TotalPages: totalPages,
		Page:       page,
		PageSize:   pageSize,
	}, nil
}

// CreateUser 创建用户
func (s *UserService) CreateUser(email, nickname, password, role string) (*UserResponse, error) {
	// 验证必填字段
	if email == "" {
		return nil, errors.New("邮箱不能为空")
	}
	if nickname == "" {
		return nil, errors.New("昵称不能为空")
	}
	if password == "" {
		return nil, errors.New("密码不能为空")
	}

	// 验证邮箱格式
	if !strings.Contains(email, "@") {
		return nil, errors.New("邮箱格式不正确")
	}

	// 验证角色
	if role != "admin" && role != "user" {
		role = "user"
	}

	// 验证密码强度 (至少6位)
	if len(password) < 6 {
		return nil, errors.New("密码至少6位")
	}

	// 生成UUID
	userID := uuid.New().String()

	// 密码哈希
	passwordHash, err := passwordutil.HashPassword(password)
	if err != nil {
		return nil, fmt.Errorf("密码加密失败: %v", err)
	}

	// 创建用户
	user := &models.User{
		ID:           userID,
		Email:        email,
		PasswordHash: passwordHash,
		Nickname:     nickname,
		Status:       models.UserStatusActive,
	}

	// 创建用户到数据库
	if err := s.userRepo.CreateUser(user); err != nil {
		return nil, fmt.Errorf("创建用户失败: %v", err)
	}

	// 更新用户角色
	if err := s.userRepo.UpdateUserRole(userID, role); err != nil {
		return nil, fmt.Errorf("设置用户角色失败: %v", err)
	}

	// 返回用户信息
	return &UserResponse{
		ID:        user.ID,
		Username:  user.Nickname,
		Email:     user.Email,
		Role:      role,
		Status:    "active",
		CreatedAt: user.CreatedAt.Format("2006-01-02T15:04:05Z"),
	}, nil
}

// UpdatePassword 修改密码
func (s *UserService) UpdatePassword(userID, newPassword string) error {
	// 验证必填字段
	if userID == "" {
		return errors.New("用户ID不能为空")
	}
	if newPassword == "" {
		return errors.New("新密码不能为空")
	}

	// 验证密码强度 (至少6位)
	if len(newPassword) < 6 {
		return errors.New("密码至少6位")
	}

	// 密码哈希
	passwordHash, err := passwordutil.HashPassword(newPassword)
	if err != nil {
		return fmt.Errorf("密码加密失败: %v", err)
	}

	// 更新密码
	if err := s.userRepo.UpdatePassword(userID, passwordHash); err != nil {
		return fmt.Errorf("更新密码失败: %v", err)
	}

	return nil
}
