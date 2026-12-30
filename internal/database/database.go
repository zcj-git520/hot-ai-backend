package database

import (
	"fmt"
	"log"

	"hot-ai-backend/internal/models"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var DB *gorm.DB

// Config 数据库配置
type Config struct {
	Host     string
	Port     int
	User     string
	Password string
	DBName   string
}

// InitDB 初始化数据库连接
func InitDB(cfg Config) error {
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?charset=utf8mb4&collation=utf8mb4_unicode_ci&parseTime=True&loc=Local",
		cfg.User,
		cfg.Password,
		cfg.Host,
		cfg.Port,
		cfg.DBName,
	)

	var err error
	DB, err = gorm.Open(mysql.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Info),
	})

	if err != nil {
		return fmt.Errorf("failed to connect database: %w", err)
	}

	log.Println("Database connection established")
	return nil
}

// GetDB 获取数据库实例
func GetDB() *gorm.DB {
	return DB
}

// InitDBFromGorm 用已有的 gorm 连接初始化全局 DB。
//
// 给那些自己建连接的场景用（cmd/push-worker、cmd/weekly-digest）：
// 它们需要带额外参数的连接（超时、prepare statement 等），
// 不想走 InitDB 的 DSN 拼装路径。仓储层统一走 database.GetDB()，
// 所以这里把连接挂到全局即可。
func InitDBFromGorm(db *gorm.DB) error {
	if db == nil {
		return fmt.Errorf("gorm db is nil")
	}
	DB = db
	return nil
}

// AutoMigrate 自动迁移数据库表
func AutoMigrate() error {
	if DB == nil {
		return fmt.Errorf("database not initialized")
	}

	err := DB.AutoMigrate(
		&models.User{},
		&models.Role{},
		&models.Permission{},
		&models.UserRole{},
		&models.RolePermission{},
		&models.Favorite{},
		&models.RefreshToken{},
		&models.CrawlerSource{},
		&models.CrawlerFetchLog{},
		&models.Article{},
		&models.Category{},
		&models.Source{},
		&models.Tag{},
		&models.ArticleStats{},
		&models.ArticleTagRelation{},
		&models.Profession{},
		&models.RiskLevelInfo{},
	)

	if err != nil {
		return fmt.Errorf("failed to auto migrate: %w", err)
	}

	log.Println("Database tables migrated successfully")
	return nil
}

// CloseDB 关闭数据库连接
func CloseDB() error {
	if DB == nil {
		return nil
	}

	sqlDB, err := DB.DB()
	if err != nil {
		return fmt.Errorf("failed to get underlying sql.DB: %w", err)
	}

	err = sqlDB.Close()
	if err != nil {
		return fmt.Errorf("failed to close database: %w", err)
	}

	log.Println("Database connection closed")
	return nil
}
