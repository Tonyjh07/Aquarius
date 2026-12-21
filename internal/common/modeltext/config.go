package modeltext

// ConfigChangedNote 部署级上限收紧导致本会话档位被强制降档时的注入正文（PERM）。
// 不带旧新值：模型只需要知道判定可能变严，不需要读出内部档位名。
const ConfigChangedNote = "Deployment configuration changed. A stricter permission ceiling now applies to this session; actions that previously ran without confirmation may now require approval. Stay within calls that are allowed under the current permissions and ask the user when an action needs approval."
