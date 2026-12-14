package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

// PayloadType xác định loại vật phẩm đang nằm trong đường ống
type PayloadType int

const (
	PayloadEmpty       PayloadType = iota // Đường ống đang rỗng
	PayloadText                           // Đang chứa 1 đoạn Lệnh / Script / Text
	PayloadFile                           // Đang chứa 1 File duy nhất
	PayloadChunkStream                    // Đang trong phiên truyền file lớn cắt mảnh 16MB
)

const (
	ChunkSize       = 16 * 1024 * 1024 // 16MB mặc định
	SubChunkSize    = 256 * 1024       // 256KB mỗi vi khung truyền xuyên thấu
	MaxChunkSize    = 32 * 1024 * 1024 // 32MB tối đa
	ChunkIdleHold   = 10 * time.Minute // Thời gian giữ Chunk 0 tối đa nếu RX chưa kết nối
	ChunkStallLimit = 45 * time.Second // Thời gian chờ tối đa khi truyền 1 chunk
)

var subChunkPool = sync.Pool{
	New: func() any {
		b := make([]byte, SubChunkSize)
		return &b
	},
}

// SubChunkFrame đại diện cho 1 vi khung 256KB truyền xuyên thấu trực tiếp sang RX
type SubChunkFrame struct {
	Data   []byte
	BufPtr *[]byte
	EOF    bool
	Offset int64
}

// ChunkStreamPipe là đường ống truyền các vi khung cho một chunk cụ thể
type ChunkStreamPipe struct {
	Index  int
	frames chan *SubChunkFrame
}

func NewChunkStreamPipe(index int, bufferFrames int) *ChunkStreamPipe {
	if bufferFrames < 32 {
		bufferFrames = 32
	}
	return &ChunkStreamPipe{
		Index:  index,
		frames: make(chan *SubChunkFrame, bufferFrames),
	}
}

func (p *ChunkStreamPipe) WriteFrame(frame *SubChunkFrame, doneChan chan struct{}, timeout time.Duration) bool {
	select {
	case p.frames <- frame:
		return true
	case <-doneChan:
		return false
	case <-time.After(timeout):
		return false
	}
}

func (p *ChunkStreamPipe) ReadFrame(doneChan chan struct{}, timeout time.Duration) (*SubChunkFrame, bool) {
	select {
	case frame, ok := <-p.frames:
		if !ok {
			return nil, false
		}
		return frame, true
	case <-doneChan:
		return nil, false
	case <-time.After(timeout):
		return nil, false
	}
}

// ChunkSession quản lý luân chuyển các chunk và vi khung 256KB theo cơ chế Turbo HTTP Pipelining
type ChunkSession struct {
	sync.RWMutex
	SessionID   string
	FileName    string
	TotalSize   int64
	TotalChunks int
	ChunkSize   int
	CreatedAt   time.Time
	LastActive  time.Time

	// Chỉ số chunk mà RX đang đọc (bắt đầu từ 0)
	currentRxChunk int

	// Tổng số byte đã thực sự xả thành công xuống socket RX (để chống lặp byte khi retry giữa chừng)
	FlushedTotalBytes int64

	// Bảng quản lý pipe cho từng chunk
	pipes map[int]*ChunkStreamPipe

	// Kênh thông báo khi RX chuyển sang chunk tiếp theo
	advanceChan chan struct{}

	// Kênh đồng bộ và ngắt
	doneChan  chan struct{}
	cancelled bool
	cancelMsg string

	// Timer tự hủy Chunk 0 nếu RX không vào sau 10 phút
	idleTimer *time.Timer
}

func NewChunkSession(sessionID, fileName string, totalSize int64, totalChunks int, chunkSize int) *ChunkSession {
	if chunkSize <= 0 {
		chunkSize = ChunkSize
	}
	return &ChunkSession{
		SessionID:   sessionID,
		FileName:    fileName,
		TotalSize:   totalSize,
		TotalChunks: totalChunks,
		ChunkSize:   chunkSize,
		CreatedAt:   time.Now(),
		LastActive:  time.Now(),
		pipes:       make(map[int]*ChunkStreamPipe),
		advanceChan: make(chan struct{}),
		doneChan:    make(chan struct{}),
	}
}

// GetOrCreatePipe lấy hoặc khởi tạo pipe cho chunkIndex
func (s *ChunkSession) GetOrCreatePipe(index int) *ChunkStreamPipe {
	s.Lock()
	defer s.Unlock()

	pipe, exists := s.pipes[index]
	if !exists {
		// Dung lượng đệm khung: đủ cho toàn bộ chunk (tối đa 128 khung = 32MB)
		framesCount := s.ChunkSize / SubChunkSize
		if framesCount < 32 {
			framesCount = 32
		}
		if framesCount > 128 {
			framesCount = 128
		}
		pipe = NewChunkStreamPipe(index, framesCount)
		s.pipes[index] = pipe
	}
	return pipe
}

// WaitForUploadSlot kiểm tra và chờ quyền nạp chunk (tối đa 2 chunk chạy song song gối đầu: chunkIndex <= currentRxChunk + 1)
func (s *ChunkSession) WaitForUploadSlot(chunkIndex int, timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	for {
		s.RLock()
		if s.cancelled {
			s.RUnlock()
			return false
		}
		if chunkIndex <= s.currentRxChunk+1 {
			s.RUnlock()
			return true
		}
		ch := s.advanceChan
		done := s.doneChan
		s.RUnlock()

		select {
		case <-ch:
			// RX đã chuyển chunk, kiểm tra lại điều kiện
		case <-done:
			return false
		case <-timer.C:
			return false
		}
	}
}

// AdvanceRxChunk thông báo chunkIndex đã được xả xong sang RX
func (s *ChunkSession) AdvanceRxChunk(index int) {
	s.Lock()
	if index >= s.currentRxChunk {
		s.currentRxChunk = index + 1
	}
	if pipe, exists := s.pipes[index]; exists {
		delete(s.pipes, index)
		close(pipe.frames)
	}
	oldAdv := s.advanceChan
	s.advanceChan = make(chan struct{})
	s.Unlock()

	close(oldAdv)
}

// GetChunkStartOffset trả về vị trí byte bắt đầu của chunk trong file
func (s *ChunkSession) GetChunkStartOffset(index int) int64 {
	return int64(index) * int64(s.ChunkSize)
}

// Cancel hủy phiên truyền file do một trong hai bên ngắt hoặc quá hạn
func (s *ChunkSession) Cancel(reason string) {
	s.Lock()
	if s.cancelled {
		s.Unlock()
		return
	}
	s.cancelled = true
	s.cancelMsg = reason
	if s.idleTimer != nil {
		s.idleTimer.Stop()
	}
	close(s.doneChan)

	// Dọn dẹp và thu hồi các buffer đang nằm trong các pipe về subChunkPool
	for idx, pipe := range s.pipes {
		close(pipe.frames)
		for frame := range pipe.frames {
			if frame.BufPtr != nil {
				subChunkPool.Put(frame.BufPtr)
			}
		}
		delete(s.pipes, idx)
	}
	s.Unlock()
}

// PipeSlot là khe cắm nguyên tử duy nhất của phòng (chỉ chứa 1 vật phẩm tại 1 thời điểm)
type PipeSlot struct {
	Type      PayloadType
	TextData  string
	FileName  string
	FileData  []byte // Dùng cho file <= 15MB lưu trong RAM
	TempPath  string // Dùng cho file > 15MB lưu trên đĩa tạm
	FileSize  int64
	CreatedAt time.Time
}

// ActiveConn đại diện cho 1 kết nối vật lý đang cắm vào một đầu dây
type ActiveConn struct {
	ID          string    // Mã định danh duy nhất của phiên kết nối (conn_id)
	ConnectedAt time.Time // Thời điểm kết nối bắt đầu
}

// RoomState đại diện cho một sợi dây 1 chiều nối từ Sender sang Receiver
type RoomState struct {
	sync.RWMutex
	Slug string

	// Khe cắm dữ liệu nguyên tử (Single Slot)
	Slot PipeSlot

	// Cơ chế Khóa Kết Nối Vật Lý 1-1 Thuần Túy (Pure Physical Connection Lock)
	SenderConn   *ActiveConn // Kết nối duy nhất đang giữ đầu phát (*-s)
	ReceiverConn *ActiveConn // Kết nối duy nhất đang giữ đầu nhận (*-r)

	BurnAfterRead bool // Tự hủy dữ liệu ngay sau khi Máy B rút ra 1 lần
	LastActive    time.Time

	// Subscribers SSE cập nhật trạng thái cho Web UI
	sseSubscribers map[chan string]bool

	// Dành cho Live Terminal Pipe (-s / -r streaming liên tục)
	streamSubscribers map[chan string]bool

	// Dành cho Zero-Storage Pass-Through Pipe (File cực lớn)
	pipeReader *io.PipeReader
	pipeWriter *io.PipeWriter
	pipeLock   sync.Mutex

	// Dành cho cơ chế 16MB Chunked Dual-Buffering Pipe
	ChunkSess *ChunkSession
}

// RoomSummary biểu diễn ảnh chụp trạng thái phòng cho Host Control Panel
type RoomSummary struct {
	Slug           string `json:"slug"`
	PayloadType    string `json:"payload_type"`
	FileName       string `json:"file_name,omitempty"`
	FileSize       int64  `json:"file_size,omitempty"`
	TextLength     int    `json:"text_length,omitempty"`
	SenderActive   bool   `json:"sender_active"`
	ReceiverActive bool   `json:"receiver_active"`
	IdleSeconds    int64  `json:"idle_seconds"`
}

// RoomManager quản lý danh sách các sợi dây phòng trong RAM
type RoomManager struct {
	sync.RWMutex
	rooms   map[string]*RoomState
	maxIdle time.Duration
}

var globalRooms = &RoomManager{
	rooms:   make(map[string]*RoomState),
	maxIdle: 2 * time.Hour,
}

// SetMaxIdle cập nhật thời gian hết hạn phòng động
func (m *RoomManager) SetMaxIdle(d time.Duration) {
	if d < time.Minute {
		d = time.Minute
	}
	m.Lock()
	m.maxIdle = d
	m.Unlock()
}

// ListRooms trả về danh sách tóm tắt các phòng đang tồn tại trong RAM
func (m *RoomManager) ListRooms() []RoomSummary {
	m.RLock()
	roomsCopy := make([]*RoomState, 0, len(m.rooms))
	for _, r := range m.rooms {
		roomsCopy = append(roomsCopy, r)
	}
	m.RUnlock()

	now := time.Now()
	result := make([]RoomSummary, 0, len(roomsCopy))
	for _, r := range roomsCopy {
		r.RLock()
		pType := "empty"
		fileName := ""
		var fileSize int64
		textLen := 0
		switch r.Slot.Type {
		case PayloadText:
			pType = "text"
			textLen = len(r.Slot.TextData)
		case PayloadFile:
			pType = "file"
			fileName = r.Slot.FileName
			fileSize = r.Slot.FileSize
		case PayloadChunkStream:
			pType = "chunk"
			fileName = r.Slot.FileName
			fileSize = r.Slot.FileSize
		}
		idle := int64(now.Sub(r.LastActive).Seconds())
		if idle < 0 {
			idle = 0
		}
		result = append(result, RoomSummary{
			Slug:           r.Slug,
			PayloadType:    pType,
			FileName:       fileName,
			FileSize:       fileSize,
			TextLength:     textLen,
			SenderActive:   r.SenderConn != nil,
			ReceiverActive: r.ReceiverConn != nil,
			IdleSeconds:    idle,
		})
		r.RUnlock()
	}
	return result
}

// NewRoom khởi tạo một sợi dây phòng mới
func NewRoom(slug string) *RoomState {
	return &RoomState{
		Slug: slug,
		Slot: PipeSlot{
			Type:      PayloadEmpty,
			CreatedAt: time.Now(),
		},
		BurnAfterRead:     true, // Mặc định tự hủy sau khi nhận để an toàn bảo mật
		sseSubscribers:    make(map[chan string]bool),
		streamSubscribers: make(map[chan string]bool),
		LastActive:        time.Now(),
	}
}

// GetOrCreate lấy hoặc tạo mới phòng theo slug cơ sở (ví dụ: "1")
func (m *RoomManager) GetOrCreate(slug string) *RoomState {
	m.Lock()
	defer m.Unlock()

	room, exists := m.rooms[slug]
	if !exists {
		room = NewRoom(slug)
		m.rooms[slug] = room
	}
	room.Touch()
	return room
}

// Get tìm phòng đang tồn tại
func (m *RoomManager) Get(slug string) (*RoomState, bool) {
	m.RLock()
	defer m.RUnlock()

	room, exists := m.rooms[slug]
	return room, exists
}

// Delete xóa phòng và giải phóng tài nguyên
func (m *RoomManager) Delete(slug string) {
	m.Lock()
	room, exists := m.rooms[slug]
	if exists {
		delete(m.rooms, slug)
	}
	m.Unlock()

	if exists && room != nil {
		room.Cleanup()
	}
}

// StartTTLWorker định kỳ dọn dẹp các phòng quá hạn không hoạt động
func (m *RoomManager) StartTTLWorker(checkInterval time.Duration, defaultMaxIdle time.Duration) {
	m.Lock()
	if m.maxIdle == 0 {
		m.maxIdle = defaultMaxIdle
	}
	m.Unlock()

	go func() {
		ticker := time.NewTicker(checkInterval)
		defer ticker.Stop()

		for range ticker.C {
			now := time.Now()
			var expiredSlugs []string

			m.RLock()
			limit := m.maxIdle
			if limit <= 0 {
				limit = defaultMaxIdle
			}
			for slug, room := range m.rooms {
				room.RLock()
				if now.Sub(room.LastActive) > limit {
					expiredSlugs = append(expiredSlugs, slug)
				}
				room.RUnlock()
			}
			m.RUnlock()

			for _, slug := range expiredSlugs {
				m.Delete(slug)
			}
		}
	}()
}

// Touch cập nhật thời gian hoạt động gần nhất
func (r *RoomState) Touch() {
	r.LastActive = time.Now()
}

// Cleanup dọn dẹp file tạm và đóng các channel
func (r *RoomState) Cleanup() {
	r.Lock()
	defer r.Unlock()

	if r.ChunkSess != nil {
		r.ChunkSess.Cancel("Room cleanup")
		r.ChunkSess = nil
	}

	if r.Slot.TempPath != "" {
		_ = os.Remove(r.Slot.TempPath)
	}
	r.Slot = PipeSlot{Type: PayloadEmpty}

	for ch := range r.sseSubscribers {
		close(ch)
	}
	r.sseSubscribers = make(map[chan string]bool)

	for ch := range r.streamSubscribers {
		close(ch)
	}
	r.streamSubscribers = make(map[chan string]bool)

	if r.pipeWriter != nil {
		_ = r.pipeWriter.Close()
	}
}

// SetText nạp một đoạn Text/Script vào đường ống (thay thế vật phẩm cũ)
func (r *RoomState) SetText(text string) {
	r.Lock()
	defer r.Unlock()

	if r.ChunkSess != nil {
		r.ChunkSess.Cancel("Replaced by text")
		r.ChunkSess = nil
	}

	// Dọn dẹp file tạm cũ nếu có
	if r.Slot.TempPath != "" {
		_ = os.Remove(r.Slot.TempPath)
	}

	r.Slot = PipeSlot{
		Type:      PayloadText,
		TextData:  text,
		CreatedAt: time.Now(),
	}
	r.Touch()
}

// SetFile nạp một File nhị phân vào đường ống (thay thế vật phẩm cũ)
func (r *RoomState) SetFile(name string, size int64, data []byte, tempPath string) {
	r.Lock()
	defer r.Unlock()

	if r.ChunkSess != nil {
		r.ChunkSess.Cancel("Replaced by single file")
		r.ChunkSess = nil
	}

	// Dọn dẹp file tạm cũ nếu có
	if r.Slot.TempPath != "" && r.Slot.TempPath != tempPath {
		_ = os.Remove(r.Slot.TempPath)
	}

	r.Slot = PipeSlot{
		Type:      PayloadFile,
		FileName:  name,
		FileSize:  size,
		FileData:  data,
		TempPath:  tempPath,
		CreatedAt: time.Now(),
	}
	r.Touch()
}

// StartChunkSession khởi tạo phiên truyền file cắt mảnh Turbo HTTP mới
func (r *RoomState) StartChunkSession(sessionID, fileName string, totalSize int64, totalChunks int, chunkSize int) *ChunkSession {
	r.Lock()
	defer r.Unlock()

	if r.ChunkSess != nil {
		r.ChunkSess.Cancel("Superseded by new session")
		r.ChunkSess = nil
	}

	if r.Slot.TempPath != "" {
		_ = os.Remove(r.Slot.TempPath)
	}

	sess := NewChunkSession(sessionID, fileName, totalSize, totalChunks, chunkSize)
	r.ChunkSess = sess
	r.Slot = PipeSlot{
		Type:      PayloadChunkStream,
		FileName:  fileName,
		FileSize:  totalSize,
		CreatedAt: time.Now(),
	}
	r.Touch()
	return sess
}

// GetChunkSession lấy session truyền file cắt mảnh hiện tại (nếu có)
func (r *RoomState) GetChunkSession() *ChunkSession {
	r.RLock()
	defer r.RUnlock()
	return r.ChunkSess
}

// ClearSlot rút cạn đường ống về trạng thái Rỗng
func (r *RoomState) ClearSlot() {
	r.Lock()
	defer r.Unlock()

	if r.ChunkSess != nil {
		r.ChunkSess.Cancel("Slot cleared")
		r.ChunkSess = nil
	}

	if r.Slot.TempPath != "" {
		_ = os.Remove(r.Slot.TempPath)
	}
	r.Slot = PipeSlot{Type: PayloadEmpty}
	r.Touch()
}

// =========================================================================
// QUẢN LÝ KHÓA KẾT NỐI VẬT LÝ (PHYSICAL CONNECTION LOCK)
// =========================================================================

// AcquireSender cố gắng chiếm giữ đầu phát (*-s). Hỗ trợ cờ force để cướp quyền nếu tab cũ bị treo.
func (r *RoomState) AcquireSender(connID string, force bool) (bool, string) {
	r.Lock()
	defer r.Unlock()

	if r.SenderConn == nil || r.SenderConn.ID == connID || force {
		r.SenderConn = &ActiveConn{
			ID:          connID,
			ConnectedAt: time.Now(),
		}
		r.broadcastSSEInternal("sender_paired", connID)
		return true, ""
	}

	return false, "Sender end (*-s) is already held by another active window/connection. Line busy."
}

// ReleaseSender giải phóng đầu phát (*-s) khi kết nối đóng
func (r *RoomState) ReleaseSender(connID string) {
	r.Lock()
	defer r.Unlock()

	if r.SenderConn != nil && r.SenderConn.ID == connID {
		r.SenderConn = nil
		r.broadcastSSEInternal("sender_unpaired", "")
	}
}

// CheckSenderAuth kiểm tra quyền gửi dữ liệu vào đầu phát (*-s)
func (r *RoomState) CheckSenderAuth(connID string) (bool, string) {
	r.Lock()
	defer r.Unlock()

	if connID != "" && r.SenderConn != nil {
		r.SenderConn.ID = connID
	}
	return true, ""
}

// AcquireReceiver cố gắng chiếm giữ đầu nhận (*-r). Hỗ trợ cờ force để cướp quyền nếu tab cũ bị treo.
func (r *RoomState) AcquireReceiver(connID string, force bool) (bool, string) {
	r.Lock()
	defer r.Unlock()

	if r.ReceiverConn == nil || r.ReceiverConn.ID == connID || force {
		r.ReceiverConn = &ActiveConn{
			ID:          connID,
			ConnectedAt: time.Now(),
		}
		r.broadcastSSEInternal("partner_paired", connID)
		return true, ""
	}

	return false, "Receiver end (*-r) is already held by another active window/connection. Line busy."
}

// ReleaseReceiver giải phóng đầu nhận (*-r) khi kết nối đóng
func (r *RoomState) ReleaseReceiver(connID string) {
	r.Lock()
	defer r.Unlock()

	if r.ReceiverConn != nil && r.ReceiverConn.ID == connID {
		r.ReceiverConn = nil
		r.broadcastSSEInternal("partner_unpaired", "")
	}
}

// ResetReceiver cưỡng chế giải phóng đầu nhận (nút Unpair trên UI bên phát)
func (r *RoomState) ResetReceiver() {
	r.Lock()
	defer r.Unlock()

	r.ReceiverConn = nil
	r.broadcastSSEInternal("partner_unpaired", "")
}

// CheckReceiverAuth kiểm tra quyền cắm vào đầu nhận (*-r) để lấy dữ liệu
func (r *RoomState) CheckReceiverAuth(connID string) (bool, string) {
	r.RLock()
	defer r.RUnlock()

	// Luôn cho phép lấy dữ liệu khi đọc một lần (CLI hoặc Web đã ghép nối)
	return true, ""
}

// =========================================================================
// REALTIME EVENTS & STREAMING
// =========================================================================

// SubscribeSSE đăng ký kênh cập nhật giao diện Web
func (r *RoomState) SubscribeSSE() chan string {
	r.Lock()
	defer r.Unlock()

	ch := make(chan string, 20)
	r.sseSubscribers[ch] = true
	return ch
}

// UnsubscribeSSE hủy đăng ký kênh SSE
func (r *RoomState) UnsubscribeSSE(ch chan string) {
	r.Lock()
	defer r.Unlock()

	if _, ok := r.sseSubscribers[ch]; ok {
		delete(r.sseSubscribers, ch)
		close(ch)
	}
}

// BroadcastSSE đẩy dữ liệu sự kiện tới tất cả Web UI đang mở
func (r *RoomState) BroadcastSSE(event string, data string) {
	r.RLock()
	defer r.RUnlock()
	r.broadcastSSEInternal(event, data)
}

func (r *RoomState) broadcastSSEInternal(event string, data string) {
	msg := fmt.Sprintf("event: %s\ndata: %s\n\n", event, strings.ReplaceAll(data, "\n", "\\n"))
	for ch := range r.sseSubscribers {
		select {
		case ch <- msg:
		default:
		}
	}
}

// SubscribeStream đăng ký nhận lệnh Live Terminal Pipe
func (r *RoomState) SubscribeStream() chan string {
	r.Lock()
	defer r.Unlock()

	ch := make(chan string, 10)
	r.streamSubscribers[ch] = true
	return ch
}

// UnsubscribeStream hủy đăng ký nhận lệnh Live Pipe
func (r *RoomState) UnsubscribeStream(ch chan string) {
	r.Lock()
	defer r.Unlock()

	if _, ok := r.streamSubscribers[ch]; ok {
		delete(r.streamSubscribers, ch)
		close(ch)
	}
}

// BroadcastCommand gửi lệnh tới bash của Máy B
func (r *RoomState) BroadcastCommand(cmd string) {
	r.RLock()
	defer r.RUnlock()

	for ch := range r.streamSubscribers {
		select {
		case ch <- cmd:
		default:
		}
	}
}
