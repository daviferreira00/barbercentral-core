package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"barbercentral-core/internal/whatsapp"
)

type Service interface {
	ListChats(ctx context.Context, clientID string) ([]Chat, error)
	ListMessages(ctx context.Context, clientID, chatID string) ([]Message, error)
	SendMessage(ctx context.Context, clientID string, req SendMessageRequest) (*Message, error)
	ProcessWebhook(ctx context.Context, payload WebhookPayload) error
	SendButtonsMessage(ctx context.Context, clientID, number, title, text, footer string) error
	SendOTPButtonsMessage(ctx context.Context, clientID, number, title, text, footer, buttonText string) error
}

type service struct {
	repo   Repository
	waRepo whatsapp.Repository
}

func NewService(repo Repository, waRepo whatsapp.Repository) Service {
	return &service{
		repo:   repo,
		waRepo: waRepo,
	}
}

func getEvoCredentials() (string, string) {
	url := os.Getenv("EVOLUTION_API_URL")
	if url == "" {
		url = "https://wapi.hub1.com.br"
	}
	key := os.Getenv("EVOLUTION_API_KEY")
	if key == "" {
		key = "d9a294a36e9ce21bc82dee90764a8b9e07cba939bc236e79"
	}
	return url, key
}

// phoneSeparators separa cadastros com mais de um telefone no mesmo campo
// (ex.: "11 99999-8888 / 11 98888-7777"). O hífen não entra: faz parte do formato comum.
var phoneSeparators = strings.NewReplacer("/", ",", ";", ",", "|", ",", " ou ", ",", " OU ", ",", " e ", ",", " E ", ",")

// cleanNumber normaliza o telefone para o formato da Evolution API (só dígitos, com DDI 55).
// Se o campo tiver mais de um número, usa o primeiro que parecer um telefone válido.
func cleanNumber(number string) string {
	for _, part := range strings.Split(phoneSeparators.Replace(number), ",") {
		if d := digitsOnly(part); len(d) >= 10 {
			number = part
			break
		}
	}
	return withCountryCode(digitsOnly(number))
}

func digitsOnly(number string) string {
	var clean []rune
	for _, r := range number {
		if r >= '0' && r <= '9' {
			clean = append(clean, r)
		}
	}
	return string(clean)
}

func withCountryCode(s string) string {
	if len(s) == 10 || len(s) == 11 {
		s = "55" + s
	}
	return s
}

// pickInstance escolhe a instância de WhatsApp usada para envios da barbearia.
// Prioriza instâncias conectadas (state "open") e, entre elas, a da barbearia
// (sem profissional vinculado). Se nenhuma estiver conectada, usa a primeira
// cadastrada e registra um aviso, para manter o comportamento anterior.
func (s *service) pickInstance(ctx context.Context, clientID string) (*whatsapp.WhatsAppInstance, error) {
	instances, err := s.waRepo.ListInstancesByClientID(ctx, clientID)
	if err != nil {
		return nil, err
	}
	if len(instances) == 0 {
		return nil, fmt.Errorf("sua barbearia não possui nenhum canal de WhatsApp cadastrado ou ativo")
	}

	var connected []*whatsapp.WhatsAppInstance
	for i := range instances {
		if s.connectionState(ctx, instances[i].InstanceName) == "open" {
			connected = append(connected, &instances[i])
		}
	}
	for _, inst := range connected {
		if inst.ProfessionalID == nil || *inst.ProfessionalID == "" {
			return inst, nil
		}
	}
	if len(connected) > 0 {
		return connected[0], nil
	}

	log.Warn().Str("client_id", clientID).Str("instance", instances[0].InstanceName).
		Msg("nenhuma instância de WhatsApp conectada; tentando enviar pela primeira cadastrada")
	return &instances[0], nil
}

// connectionState consulta o estado da instância na Evolution API ("open", "close", "connecting").
// Retorna "" se não for possível consultar.
func (s *service) connectionState(ctx context.Context, instanceName string) string {
	evoURL, evoKey := getEvoCredentials()
	req, err := http.NewRequestWithContext(ctx, "GET", evoURL+"/instance/connectionState/"+instanceName, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("apikey", evoKey)

	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		log.Warn().Err(err).Str("instance", instanceName).Msg("falha ao consultar estado da instância de WhatsApp")
		return ""
	}
	defer resp.Body.Close()

	var result struct {
		Instance struct {
			State string `json:"state"`
		} `json:"instance"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&result)
	return result.Instance.State
}

func (s *service) ListChats(ctx context.Context, clientID string) ([]Chat, error) {
	return s.repo.ListChats(ctx, clientID)
}

func (s *service) ListMessages(ctx context.Context, clientID, chatID string) ([]Message, error) {
	// Primeiro valida se o chat pertence ao clientID
	chat, err := s.repo.GetChatByID(ctx, clientID, chatID)
	if err != nil {
		return nil, err
	}

	// Zera o contador de não lidas ao abrir a conversa
	_ = s.repo.ResetUnreadCount(ctx, clientID, chatID)

	return s.repo.ListMessages(ctx, chat.ID)
}

func (s *service) SendMessage(ctx context.Context, clientID string, req SendMessageRequest) (*Message, error) {
	if req.ContactNumber == "" || req.Content == "" {
		return nil, fmt.Errorf("número de contato e conteúdo são obrigatórios")
	}

	// 1. Achar o canal de WhatsApp conectado da barbearia
	activeInst, err := s.pickInstance(ctx, clientID)
	if err != nil {
		return nil, err
	}

	// 2. Chamar Evolution API para disparar a mensagem
	evoURL, evoKey := getEvoCredentials()
	payload := map[string]interface{}{
		"number":      cleanNumber(req.ContactNumber),
		"text":        req.Content,
		"delay":       1200,
		"linkPreview": false,
	}

	bodyBytes, _ := json.Marshal(payload)
	postURL := fmt.Sprintf("%s/message/sendText/%s", evoURL, activeInst.InstanceName)
	httpReq, err := http.NewRequestWithContext(ctx, "POST", postURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("apikey", evoKey)
	httpReq.Header.Set("Content-Type", "application/json")

	httpClient := &http.Client{Timeout: 10 * time.Second}
	resp, err := httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("falha ao enviar mensagem via Evolution API: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return nil, fmt.Errorf("Evolution API retornou status de erro: %d", resp.StatusCode)
	}

	var evoResp struct {
		Key struct {
			ID string `json:"id"`
		} `json:"key"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&evoResp)

	realMsgID := evoResp.Key.ID
	if realMsgID == "" {
		realMsgID = "out_" + uuid.New().String()[:12]
	}

	// 3. Registrar conversa e mensagem no banco local
	contactName := req.ContactNumber
	chat, err := s.repo.GetOrCreateChat(ctx, clientID, cleanNumber(req.ContactNumber), contactName)
	if err != nil {
		return nil, err
	}

	// Busca e salva a foto do perfil assincronamente se ainda não estiver preenchida
	if chat.ProfilePicUrl == nil || *chat.ProfilePicUrl == "" {
		go s.fetchAndSaveProfilePic(activeInst.InstanceName, req.ContactNumber, chat.ID)
	}

	msg := &Message{
		ID:        uuid.New().String(),
		ChatID:    chat.ID,
		MessageID: realMsgID,
		Direction: DirectionOutbound,
		Content:   req.Content,
		CreatedAt: time.Now(),
	}

	err = s.repo.SaveMessage(ctx, msg)
	if err != nil {
		return nil, err
	}

	err = s.repo.UpdateChatLastMessage(ctx, chat.ID, req.Content, false)
	if err != nil {
		return nil, err
	}

	return msg, nil
}

func (s *service) ProcessWebhook(ctx context.Context, payload WebhookPayload) error {
	// 1. Identificar se a instância pertence a algum cliente
	inst, err := s.waRepo.GetInstanceByName(ctx, payload.Instance)
	if err != nil {
		return err
	}
	if inst == nil || inst.ClientID == nil {
		return nil // Ignora webhook de instâncias não pertencentes ao sistema
	}
	clientID := *inst.ClientID

	remoteJid := payload.Data.Key.RemoteJid
	if remoteJid == "" || strings.Contains(remoteJid, "@g.us") {
		return nil // Ignorar mensagens de grupo
	}
	contactNumber := cleanNumber(remoteJid)

	// 2. Tratar resposta aos botões de confirmação/cancelamento
	selectedButtonID := payload.Data.Message.ButtonsResponseMessage.SelectedButtonId
	if selectedButtonID != "" {
		return s.processButtonResponse(ctx, clientID, contactNumber, selectedButtonID)
	}

	// Tratar mensagem de texto convencional
	textMsg := payload.Data.Message.Conversation
	if textMsg == "" {
		textMsg = payload.Data.Message.ExtendedTextMessage.Text
	}

	if textMsg == "" {
		return nil // Ignorar se não houver conteúdo legível de texto
	}

	direction := DirectionInbound
	if payload.Data.Key.FromMe {
		direction = DirectionOutbound
	}

	contactName := payload.Data.PushName
	if payload.Data.Key.FromMe || contactName == "" {
		contactName = contactNumber
	}

	chat, err := s.repo.GetOrCreateChat(ctx, clientID, contactNumber, contactName)
	if err != nil {
		return err
	}

	// Atualiza o pushName da conversa se recebermos um pushName válido no webhook e NÃO for uma mensagem enviada por nós (FromMe)
	if !payload.Data.Key.FromMe && payload.Data.PushName != "" {
		_ = s.repo.UpdateChatMetadata(ctx, chat.ID, payload.Data.PushName, "")
	}

	// Busca e salva a foto do perfil assincronamente se ainda não estiver preenchida
	if chat.ProfilePicUrl == nil || *chat.ProfilePicUrl == "" {
		go s.fetchAndSaveProfilePic(payload.Instance, contactNumber, chat.ID)
	}

	// Evitar duplicações caso a mensagem já tenha sido salva pelo endpoint de SendMessage
	exists, err := s.repo.HasMessage(ctx, payload.Data.Key.ID)
	if err != nil {
		return err
	}
	if exists {
		return s.repo.UpdateChatLastMessage(ctx, chat.ID, textMsg, false)
	}

	msg := &Message{
		ID:        uuid.New().String(),
		ChatID:    chat.ID,
		MessageID: payload.Data.Key.ID,
		Direction: direction,
		Content:   textMsg,
		CreatedAt: time.Now(),
	}

	err = s.repo.SaveMessage(ctx, msg)
	if err != nil {
		return err
	}

	// Se for resposta de texto do cliente, processa como confirmação ou cancelamento
	if direction == DirectionInbound {
		cleanText := strings.TrimSpace(strings.ToUpper(textMsg))
		if cleanText == "SIM" || cleanText == "1" || cleanText == "CONFIRMAR" || cleanText == "CONFIRMO" {
			_ = s.processButtonResponse(ctx, clientID, contactNumber, "confirm_appointment")
		} else if cleanText == "NÃO" || cleanText == "NAO" || cleanText == "2" || cleanText == "CANCELAR" || cleanText == "CANCELA" {
			_ = s.processButtonResponse(ctx, clientID, contactNumber, "cancel_appointment")
		}
	}

	incrementUnread := (direction == DirectionInbound)
	return s.repo.UpdateChatLastMessage(ctx, chat.ID, textMsg, incrementUnread)
}

func (s *service) processButtonResponse(ctx context.Context, clientID, contactNumber, buttonID string) error {
	// Limpar o número para buscar correspondência no banco de dados do agendamento (geralmente sem código de país se DDD local)
	cleanPhone := contactNumber
	if len(cleanPhone) > 10 && cleanPhone[:2] == "55" {
		cleanPhone = cleanPhone[2:]
	}

	// 1. Buscar o ID do agendamento pendente mais recente deste cliente
	appID, err := s.repo.GetLatestPendingAppointment(ctx, clientID, cleanPhone)
	if err != nil {
		return fmt.Errorf("nenhum agendamento pendente encontrado para o contato %s: %w", cleanPhone, err)
	}

	// 2. Mapear status com base no clique do botão
	status := "confirmed"
	if buttonID == "cancel_appointment" {
		status = "cancelled"
	}

	// 3. Atualizar status no banco
	err = s.repo.UpdateAppointmentStatus(ctx, clientID, appID, status)
	if err != nil {
		return fmt.Errorf("erro ao atualizar status do agendamento %s para %s: %w", appID, status, err)
	}

	return nil
}

func (s *service) SendButtonsMessage(ctx context.Context, clientID, number, title, text, footer string) error {
	// 1. Achar o canal de WhatsApp conectado da barbearia
	activeInst, err := s.pickInstance(ctx, clientID)
	if err != nil {
		return err
	}

	// 2. Chamar Evolution API para enviar botões
	evoURL, evoKey := getEvoCredentials()
	payload := map[string]interface{}{
		"number":      cleanNumber(number),
		"title":       title,
		"description": text,
		"footer":      footer,
		"buttons": []map[string]interface{}{
			{
				"type":        "reply",
				"id":          "confirm_appointment",
				"displayText": "Confirmar",
			},
			{
				"type":        "reply",
				"id":          "cancel_appointment",
				"displayText": "Cancelar",
			},
		},
	}

	bodyBytes, _ := json.Marshal(payload)
	postURL := fmt.Sprintf("%s/message/sendButtons/%s", evoURL, activeInst.InstanceName)
	req, err := http.NewRequestWithContext(ctx, "POST", postURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return err
	}
	req.Header.Set("apikey", evoKey)
	req.Header.Set("Content-Type", "application/json")

	httpClient := &http.Client{Timeout: 10 * time.Second}
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("falha ao enviar mensagem de botão: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("Evolution API retornou status %d", resp.StatusCode)
	}

	// Registrar a mensagem enviada no chat local
	chat, err := s.repo.GetOrCreateChat(ctx, clientID, cleanNumber(number), number)
	if err == nil {
		msg := &Message{
			ID:        uuid.New().String(),
			ChatID:    chat.ID,
			MessageID: "out_btn_" + uuid.New().String()[:10],
			Direction: DirectionOutbound,
			Content:   fmt.Sprintf("[Botões de Lembrete: %s]", text),
			CreatedAt: time.Now(),
		}
		_ = s.repo.SaveMessage(ctx, msg)
		_ = s.repo.UpdateChatLastMessage(ctx, chat.ID, msg.Content, false)
	}

	return nil
}

func (s *service) fetchAndSaveProfilePic(instanceName string, number string, chatID string) {
	// Cria um contexto limpo com timeout de 10s para rodar em background
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	evoURL, evoKey := getEvoCredentials()
	postURL := fmt.Sprintf("%s/chat/fetchProfilePictureUrl/%s", evoURL, instanceName)
	payload := map[string]string{
		"number": cleanNumber(number),
	}
	bodyBytes, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, "POST", postURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return
	}
	req.Header.Set("apikey", evoKey)
	req.Header.Set("Content-Type", "application/json")

	httpClient := &http.Client{Timeout: 5 * time.Second}
	resp, err := httpClient.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return
	}

	var result struct {
		ProfilePictureUrl string `json:"profilePictureUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err == nil && result.ProfilePictureUrl != "" {
		// Salva a foto do perfil no banco
		_ = s.repo.UpdateChatMetadata(ctx, chatID, "", result.ProfilePictureUrl)
	}
}

func (s *service) SendOTPButtonsMessage(ctx context.Context, clientID, number, title, text, footer, buttonText string) error {
	// 1. Achar o canal de WhatsApp conectado da barbearia
	activeInst, err := s.pickInstance(ctx, clientID)
	if err != nil {
		return err
	}

	// 2. Chamar Evolution API para enviar botões
	evoURL, evoKey := getEvoCredentials()
	payload := map[string]interface{}{
		"number":      cleanNumber(number),
		"title":       title,
		"description": text,
		"footer":      footer,
		"buttons": []map[string]interface{}{
			{
				"type":        "reply",
				"id":          "otp_confirm",
				"displayText": buttonText,
			},
		},
	}

	bodyBytes, _ := json.Marshal(payload)
	postURL := fmt.Sprintf("%s/message/sendButtons/%s", evoURL, activeInst.InstanceName)
	req, err := http.NewRequestWithContext(ctx, "POST", postURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return err
	}
	req.Header.Set("apikey", evoKey)
	req.Header.Set("Content-Type", "application/json")

	httpClient := &http.Client{Timeout: 10 * time.Second}
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("falha ao enviar mensagem de botão OTP: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("Evolution API retornou status %d", resp.StatusCode)
	}

	return nil
}
