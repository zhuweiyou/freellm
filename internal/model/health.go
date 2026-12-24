package model

// HealthStats 是节点池在某个渠道（或聚合视图）上的健康度统计。
type HealthStats struct {
	Total   int
	Healthy int
	Cooling int
	Unknown int
}
