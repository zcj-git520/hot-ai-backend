package syncer

// PathUpdate path 字段更新动作
type PathUpdate struct {
	Set   map[string]interface{} // 要 SET 的字段（覆盖）
	Unset []string               // 要清空的字段
}

// ChapterUpdate 章节字段更新动作
type ChapterUpdate struct {
	Set    map[string]interface{}
	Unset  []string
	Action string // create | update | skip | soft_delete
}

// ApplyStrategy 根据 system / preserve 规则生成字段更新集合
// 参数：
//   strategy: YAML 字段策略
//   newSysFields: 来自源/解析后的"系统字段"快照
//   existingPreserveKeys: 已存在记录里 preserve 字段的当前值（对比"是否被管理员改过"）
//                         v1 简化：忽略存在记录时 preserve 字段全部不动（不更新）
func ApplyStrategyChapter(strategy []string, preserve []string, sysSnapshot map[string]interface{}) (set map[string]interface{}) {
	set = make(map[string]interface{})
	for _, key := range strategy {
		if v, ok := sysSnapshot[key]; ok {
			set[key] = v
		}
	}
	return set
}
