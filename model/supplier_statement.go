package model

// Browser statements are observations in the provider's display unit. They do
// not establish request identity or enter SupplierCharge or route approval.
type SupplierStatement struct {
	ID         string `gorm:"primaryKey;type:char(64)" json:"id"`
	ChannelID  int    `gorm:"index" json:"channel_id"`
	KeyLabel   string `gorm:"type:varchar(160)" json:"key_label"`
	Window     string `gorm:"type:varchar(128)" json:"window"`
	ObservedAt int64  `gorm:"index" json:"observed_at"`
	Count      int    `json:"reported_count"`
	Rows       int    `json:"row_count"`
	Reported   string `gorm:"type:varchar(80)" json:"reported_total"`
	Sum        string `gorm:"type:varchar(80)" json:"row_total"`
	Status     string `gorm:"type:varchar(32)" json:"status"`
	Details    string `gorm:"size:4194304" json:"-"`
}
