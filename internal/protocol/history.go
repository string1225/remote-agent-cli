package protocol

// Sessions and their entries travel over the authenticated server relay.
type Conversation struct {
	ArchivedAt      int64           `json:"archivedAt,omitempty"`
	DeletedAt       int64           `json:"deletedAt,omitempty"`
	CustomTitle     bool            `json:"customTitle,omitempty"`
	QueuedMessages  []QueuedMessage `json:"queuedMessages,omitempty"`
	ChannelProvider string          `json:"channelProvider,omitempty"`
	ChannelChatID   string          `json:"channelChatId,omitempty"`
	ChannelChatType string          `json:"channelChatType,omitempty"`
	ChannelName     string          `json:"channelName,omitempty"`
	ChannelPeerName string          `json:"channelPeerName,omitempty"`
	NotifyAgentID   string          `json:"notifyAgentId,omitempty"`
	NotifyServiceID string          `json:"notifyServiceId,omitempty"`
	NotifySessionID string          `json:"notifySessionId,omitempty"`
	TaskID          string          `json:"taskId,omitempty"`
	ID              string          `json:"id"`
	ServiceID       string          `json:"serviceId"`
	Title           string          `json:"title"`
	Provider        string          `json:"provider"`
	Workspace       string          `json:"workspace"`
	CreatedAt       int64           `json:"createdAt"`
	UpdatedAt       int64           `json:"updatedAt"`
	LastMessageAt   int64           `json:"lastMessageAt"`
	NativeID        string          `json:"nativeId,omitempty"`
	Kind            string          `json:"kind,omitempty"`
	Source          string          `json:"source,omitempty"`
	ParentAgentID   string          `json:"parentAgentId,omitempty"`
	ParentSessionID string          `json:"parentSessionId,omitempty"`
	ActionID        string          `json:"actionId,omitempty"`
	TaskStatus      string          `json:"taskStatus,omitempty"`
	TaskError       string          `json:"taskError,omitempty"`
	TaskAcceptedAt  int64           `json:"taskAcceptedAt,omitempty"`
	TaskStartedAt   int64           `json:"taskStartedAt,omitempty"`
	TaskCompletedAt int64           `json:"taskCompletedAt,omitempty"`

	LastCompletionAt int64 `json:"lastCompletionAt,omitempty"`
	ReadCompletionAt int64 `json:"readCompletionAt,omitempty"`
}

type ChatEntry struct {
	Activity    *RunActivity `json:"activity,omitempty"`
	Report      *WorkReport  `json:"report,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
	Seq         uint64       `json:"seq"`
	TurnID      string       `json:"turnId"`
	Role        string       `json:"role"`
	Text        string       `json:"text"`
	Kind        string       `json:"kind"`
	CreatedAt   int64        `json:"createdAt"`
}

type ConversationPage struct {
	Sessions   []Conversation `json:"sessions"`
	NextCursor uint64         `json:"nextCursor"`
}

const RecentSessionLimit = 30

type RecentSession struct {
	ClientID  string `json:"clientId,omitempty"`
	ProjectID string `json:"projectId"`
	SessionID string `json:"sessionId"`
	Title     string `json:"title"`
	ReplyAt   int64  `json:"replyAt"`
	Preview   string `json:"preview"`

	UnreadCompletionAt int64 `json:"unreadCompletionAt,omitempty"`
}

type RecentSessionsOverview struct {
	Sessions       []RecentSession `json:"sessions"`
	HasUnread      bool            `json:"hasUnread"`
	UnreadProjects []string        `json:"unreadProjects"`
}

func (s RecentSession) NewerThan(other RecentSession) bool {
	if s.ReplyAt != other.ReplyAt {
		return s.ReplyAt > other.ReplyAt
	}
	if s.ClientID != other.ClientID {
		return s.ClientID < other.ClientID
	}
	return s.SessionID < other.SessionID
}

type HistoryPage struct {
	Session     Conversation `json:"session"`
	Entries     []ChatEntry  `json:"entries"`
	NextCursor  uint64       `json:"nextCursor"`
	OlderCursor *uint64      `json:"olderCursor,omitempty"`
	HistoryEnd  uint64       `json:"historyEnd,omitempty"`
}
