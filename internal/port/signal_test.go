package port

import "testing"

// TestValidSignalTopic 信号 topic 词表与命名空间校验。
func TestValidSignalTopic(t *testing.T) {
	valid := []string{
		SignalUserMessage, SignalConfirmReply,
		SignalJobDone, SignalJobFailed, SignalWatchMatch, SignalDelegateDone,
		SignalScheduleFire, SignalGoalHeartbeat, SignalFileChanged, SignalMCPNotify,
		"plugin.foo.bar", "plugin.my-plugin.job.events",
		"peer.parent", "peer.child", "peer.free",
	}
	for _, topic := range valid {
		if !ValidSignalTopic(topic) {
			t.Errorf("ValidSignalTopic(%q) = false, want true", topic)
		}
	}
	invalid := []string{
		"", "job", "bogus.topic", "plugin.", "plugin.foo", "plugin.foo.", "plugin..bar",
		"plugin.foo/bad.topic", "peer.", "plugin.foo bar.baz",
	}
	for _, topic := range invalid {
		if ValidSignalTopic(topic) {
			t.Errorf("ValidSignalTopic(%q) = true, want false", topic)
		}
	}
}

// TestSubscribableSignalTopic band 0 交互两类不可订阅，其余词表与命名空间可订阅。
func TestSubscribableSignalTopic(t *testing.T) {
	if SubscribableSignalTopic(SignalUserMessage) || SubscribableSignalTopic(SignalConfirmReply) {
		t.Fatal("user.message / confirm.reply 不应可订阅")
	}
	for _, topic := range []string{
		SignalJobDone, SignalJobFailed, SignalWatchMatch, SignalDelegateDone,
		SignalScheduleFire, SignalGoalHeartbeat, SignalFileChanged, SignalMCPNotify,
		"plugin.foo.bar", "peer.parent",
	} {
		if !SubscribableSignalTopic(topic) {
			t.Errorf("SubscribableSignalTopic(%q) = false, want true", topic)
		}
	}
	if SubscribableSignalTopic("bogus") {
		t.Fatal("未知话题不应可订阅")
	}
}
