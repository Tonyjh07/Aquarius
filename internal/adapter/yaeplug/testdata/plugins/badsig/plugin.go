package plugin

// 签名不符：返回裸 Instance（Tier-1 形状），装载器要报因。
import v1 "github.com/Tonyjh07/Aquarius/pluginapi"

func New(cfg *v1.Host) (v1.Instance, error) { return nil, nil }
