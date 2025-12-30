package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"image/color"

	_ "github.com/mattn/go-sqlite3"
	"github.com/skip2/go-qrcode"
	"go.mau.fi/whatsmeow"
	waProto "go.mau.fi/whatsmeow/binary/proto"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"gonum.org/v1/plot"
	"gonum.org/v1/plot/plotter"
	"gonum.org/v1/plot/vg"
	"google.golang.org/protobuf/proto"
)

// SendDurationData stores send duration with timestamp
type SendDurationData struct {
	Timestamp   time.Time
	Duration    time.Duration
	MessageType string // "reaction" or "text"
}

var (
	client           *whatsmeow.Client
	deliveryTracker  = make(map[string]time.Time)
	trackerMutex     sync.RWMutex
	connected        = make(chan bool, 1) // Channel to signal when connection is ready
	sendDurationData []SendDurationData   // Store send duration data for plotting
	dataMutex        sync.RWMutex         // Mutex for sendDurationData
)

// DeviceState represents the inferred state of the device
type DeviceState string

const (
	StateUnlockedWhatsAppOpen   DeviceState = "UNLOCKED_WHATSAPP_OPEN"
	StateUnlockedWhatsAppClosed DeviceState = "UNLOCKED_WHATSAPP_CLOSED"
	StateLocked                 DeviceState = "LOCKED"
	StateUnknown                DeviceState = "UNKNOWN"
)

func main() {
	dbPath := flag.String("db", "whatsmeow.db", "Path to the database file")
	phoneNumber := flag.String("phone", "", "Your WhatsApp phone number with country code (e.g., 918191824613 or +918191824613, no dashes)")
	interval := flag.Duration("interval", 200*time.Millisecond, "Interval between message sends")
	flag.Parse()

	if *phoneNumber == "" {
		log.Fatal("Please provide your phone number using -phone flag (e.g., -phone=918191824613 or -phone=+918191824613)")
	}

	// Normalize phone number: remove +, spaces, and dashes
	normalizedPhone := *phoneNumber
	normalizedPhone = strings.ReplaceAll(normalizedPhone, "+", "")
	normalizedPhone = strings.ReplaceAll(normalizedPhone, "-", "")
	normalizedPhone = strings.ReplaceAll(normalizedPhone, " ", "")

	// Initialize database
	ctx := context.Background()
	container, err := sqlstore.New(ctx, "sqlite3", "file:"+*dbPath+"?_foreign_keys=on", nil)
	if err != nil {
		log.Fatalf("Failed to initialize database: %v", err)
	}

	// Get or create device store
	deviceStore, err := container.GetFirstDevice(ctx)
	if err != nil {
		log.Fatalf("Failed to get device: %v", err)
	}

	// Create client
	client = whatsmeow.NewClient(deviceStore, nil)

	// Add event handlers
	client.AddEventHandler(eventHandler)

	// Connect
	if client.Store.ID == nil {
		// No ID stored, new login
		qrChan, _ := client.GetQRChannel(context.Background())
		err = client.Connect()
		if err != nil {
			log.Fatalf("Failed to connect: %v", err)
		}

		for evt := range qrChan {
			if evt.Event == "code" {
				fmt.Println("\n=== QR CODE RECEIVED ===")
				fmt.Println("QR code data:", evt.Code)

				// Generate QR code PNG file
				qrFilename := "whatsapp-qr.png"
				err := qrcode.WriteFile(evt.Code, qrcode.Medium, 256, qrFilename)
				if err != nil {
					log.Printf("Failed to generate QR code image: %v", err)
				} else {
					fmt.Printf("QR code image saved to: %s\n", qrFilename)

					// Get absolute path
					absPath, _ := filepath.Abs(qrFilename)
					fmt.Printf("Full path: %s\n", absPath)
				}

				// Provide online QR code generator URL
				encodedURL := url.QueryEscape(evt.Code)
				onlineQRURL := fmt.Sprintf("https://api.qrserver.com/v1/create-qr-code/?size=300x300&data=%s", encodedURL)
				fmt.Printf("\nOr view online: %s\n", onlineQRURL)

				// Display ASCII QR code in terminal
				fmt.Println("\nASCII QR Code (scan with your phone):")
				fmt.Println("-----------------------------------")
				qrASCII, err := qrcode.New(evt.Code, qrcode.Medium)
				if err == nil {
					fmt.Println(qrASCII.ToSmallString(false))
				}
				fmt.Println("-----------------------------------")
				fmt.Println("\nScan the QR code above or open the PNG file to link your WhatsApp device.")
				fmt.Println("In WhatsApp: Settings > Linked Devices > Link a Device\n")
			} else {
				fmt.Println("Login event:", evt.Event)
			}
		}
	} else {
		// Already logged in, just connect
		err = client.Connect()
		if err != nil {
			log.Fatalf("Failed to connect: %v", err)
		}
	}

	fmt.Println("Waiting for connection to stabilize...")

	// Wait for Connected event (with timeout)
	select {
	case <-connected:
		fmt.Println("Connection confirmed! Waiting 5 seconds for stability...")
		time.Sleep(5 * time.Second)
	case <-time.After(30 * time.Second):
		fmt.Println("Warning: Connection event not received, proceeding anyway...")
		time.Sleep(5 * time.Second)
	}

	// Parse phone number to JID
	recipientJID, err := types.ParseJID(normalizedPhone + "@s.whatsapp.net")
	if err != nil {
		log.Fatalf("Failed to parse phone number: %v", err)
	}

	// Start sending reactions periodically
	ticker := time.NewTicker(*interval)
	defer ticker.Stop()

	fmt.Printf("Starting to send reactions to %s every %v\n", normalizedPhone, *interval)
	fmt.Println("Press Ctrl+C to stop and generate graph")

	// Handle graceful shutdown
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	// Send first reaction after a short delay
	time.Sleep(2 * time.Second)
	sendReactionToNonExistentMessage(recipientJID)

	// Main loop with ticker and signal handling
	go func() {
		for range ticker.C {
			sendReactionToNonExistentMessage(recipientJID)
		}
	}()

	// Wait for interrupt signal
	<-sigChan
	fmt.Println("\n\nGenerating graph...")
	generateGraph()
	fmt.Println("Graph saved to send-duration-graph.png")
	os.Exit(0)
}

// eventHandler handles all events from WhatsApp
func eventHandler(evt interface{}) {
	switch v := evt.(type) {
	case *events.Receipt:
		handleReceipt(v)
	case *events.Connected:
		fmt.Println("Connected to WhatsApp")
		// Signal that connection is ready (non-blocking)
		select {
		case connected <- true:
		default:
		}
	case *events.Disconnected:
		fmt.Println("Disconnected from WhatsApp")
		// Clear connected signal
		select {
		case <-connected:
		default:
		}
	case *events.LoggedOut:
		fmt.Println("Logged out from WhatsApp")
	}
}

// handleReceipt processes delivery and read receipts
func handleReceipt(receipt *events.Receipt) {
	trackerMutex.Lock()
	defer trackerMutex.Unlock()

	for _, msgID := range receipt.MessageIDs {
		if sendTime, exists := deliveryTracker[msgID]; exists {
			deliveryTime := time.Since(sendTime)

			var state DeviceState
			switch receipt.Type {
			case events.ReceiptTypeDelivered:
				state = analyzeDeliveryTime(deliveryTime)
				fmt.Printf("\n=== DELIVERY RECEIPT ===\n")
				fmt.Printf("Message ID: %s\n", msgID)
				fmt.Printf("Delivery Time: %v (time from send to delivery)\n", deliveryTime)
				fmt.Printf("Inferred Device State: %s\n", state)
				fmt.Printf("State Analysis:\n")
				printStateAnalysis(state, deliveryTime)
				fmt.Printf("Delivery Timestamp: %s\n", receipt.Timestamp.Format(time.RFC3339))
				fmt.Printf("========================\n\n")
			case events.ReceiptTypeRead:
				fmt.Printf("\n=== READ RECEIPT ===\n")
				fmt.Printf("Message ID: %s\n", msgID)
				fmt.Printf("Time to Read: %v (time from send to read)\n", deliveryTime)
				fmt.Printf("Read Timestamp: %s\n", receipt.Timestamp.Format(time.RFC3339))
				fmt.Printf("===================\n\n")
			}

			// Remove from tracker after processing
			delete(deliveryTracker, msgID)
		}
	}
}

// printStateAnalysis prints a detailed analysis of the device state
func printStateAnalysis(state DeviceState, deliveryTime time.Duration) {
	switch state {
	case StateUnlockedWhatsAppOpen:
		fmt.Printf("  → Phone is likely UNLOCKED with WhatsApp OPEN (delivery < 2s)\n")
	case StateUnlockedWhatsAppClosed:
		fmt.Printf("  → Phone is likely UNLOCKED but WhatsApp is in BACKGROUND (delivery 2-10s)\n")
	case StateLocked:
		fmt.Printf("  → Phone is likely LOCKED or WhatsApp is CLOSED (delivery > 10s)\n")
	default:
		fmt.Printf("  → Device state: %s\n", state)
	}
}

// sendTextMessage sends a "hii" text message (deprecated - not used anymore)
func sendTextMessage(recipientJID types.JID) {
	// Create text message
	textMessage := &waProto.Message{
		Conversation: proto.String("hii"),
	}

	// Track send time
	sendStartTime := time.Now()
	var resp whatsmeow.SendResponse
	var err error

	// Retry up to 3 times with exponential backoff
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(attempt) * 2 * time.Second
			fmt.Printf("Retrying text message after %v...\n", backoff)
			time.Sleep(backoff)
		}

		resp, err = client.SendMessage(context.Background(), recipientJID, textMessage)
		if err == nil {
			break
		}

		log.Printf("Attempt %d failed to send text message: %v", attempt+1, err)

		// If connection error, wait a bit longer
		if strings.Contains(err.Error(), "websocket") || strings.Contains(err.Error(), "disconnected") {
			time.Sleep(3 * time.Second)
		}
	}

	sendDuration := time.Since(sendStartTime)

	if err != nil {
		log.Printf("Failed to send text message after retries: %v", err)
		return
	}

	// Track the message ID for delivery time measurement
	trackerMutex.Lock()
	if resp.ID != "" {
		deliveryTracker[resp.ID] = sendStartTime
		fmt.Printf("✓ Sent text message 'hii' with ID: %s\n", resp.ID)
		fmt.Printf("  Send Duration: %v (time to send the message)\n", sendDuration)
		fmt.Printf("  Send Time: %s\n", sendStartTime.Format(time.RFC3339))

		// Store send duration data for plotting
		dataMutex.Lock()
		sendDurationData = append(sendDurationData, SendDurationData{
			Timestamp:   sendStartTime,
			Duration:    sendDuration,
			MessageType: "text",
		})
		dataMutex.Unlock()
	}
	trackerMutex.Unlock()
}

// sendReactionToNonExistentMessage sends a reaction to a non-existent message
func sendReactionToNonExistentMessage(recipientJID types.JID) {
	// Generate a fake message ID (random hex string like WhatsApp message IDs)
	fakeMessageID := generateFakeMessageID()

	// Create message key for the non-existent message
	messageKey := &waProto.MessageKey{
		RemoteJID: proto.String(recipientJID.String()),
		FromMe:    proto.Bool(false), // Assuming the message we're reacting to is not from us
		ID:        proto.String(fakeMessageID),
	}

	// Create reaction message
	reactionMessage := &waProto.Message{
		ReactionMessage: &waProto.ReactionMessage{
			Key:               messageKey,
			Text:              proto.String("👍"), // Thumbs up emoji
			SenderTimestampMS: proto.Int64(time.Now().UnixMilli()),
		},
	}

	// Send the reaction with retry logic
	sendStartTime := time.Now()
	var resp whatsmeow.SendResponse
	var err error

	// Retry up to 3 times with exponential backoff
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(attempt) * 2 * time.Second
			fmt.Printf("Retrying reaction after %v...\n", backoff)
			time.Sleep(backoff)
		}

		resp, err = client.SendMessage(context.Background(), recipientJID, reactionMessage)
		if err == nil {
			break
		}

		log.Printf("Attempt %d failed to send reaction: %v", attempt+1, err)

		// If connection error, wait a bit longer
		if strings.Contains(err.Error(), "websocket") || strings.Contains(err.Error(), "disconnected") {
			time.Sleep(3 * time.Second)
		}
	}

	sendDuration := time.Since(sendStartTime)

	if err != nil {
		log.Printf("Failed to send reaction after retries: %v", err)
		return
	}

	// Track the message ID for delivery time measurement
	// Note: WhatsApp might return a different message ID for the reaction itself
	trackerMutex.Lock()
	if resp.ID != "" {
		deliveryTracker[resp.ID] = sendStartTime
		fmt.Printf("✓ Sent reaction (👍) with ID: %s\n", resp.ID)
		fmt.Printf("  Send Duration: %v (time to send the message)\n", sendDuration)
		fmt.Printf("  Send Time: %s\n", sendStartTime.Format(time.RFC3339))

		// Store send duration data for plotting
		dataMutex.Lock()
		sendDurationData = append(sendDurationData, SendDurationData{
			Timestamp:   sendStartTime,
			Duration:    sendDuration,
			MessageType: "reaction",
		})
		dataMutex.Unlock()
	}
	trackerMutex.Unlock()
}

// generateFakeMessageID generates a random message ID similar to WhatsApp's format
func generateFakeMessageID() string {
	bytes := make([]byte, 8)
	rand.Read(bytes)
	return hex.EncodeToString(bytes)
}

// generateGraph creates a plot of send duration vs time
func generateGraph() {
	dataMutex.RLock()
	defer dataMutex.RUnlock()

	if len(sendDurationData) == 0 {
		fmt.Println("No data to plot")
		return
	}

	// Create a new plot
	p := plot.New()
	p.Title.Text = "Reaction Send Duration vs Time"
	p.X.Label.Text = "Time (seconds)"
	p.Y.Label.Text = "Send Duration (seconds)"
	p.Legend.Top = true

	// Collect all reaction data points (only reactions, no text messages)
	reactionPoints := make(plotter.XYs, 0)

	var startTime time.Time
	if len(sendDurationData) > 0 {
		startTime = sendDurationData[0].Timestamp
	}

	for _, data := range sendDurationData {
		// Only plot reaction data
		if data.MessageType == "reaction" {
			x := data.Timestamp.Sub(startTime).Seconds()
			y := data.Duration.Seconds()
			reactionPoints = append(reactionPoints, plotter.XY{X: x, Y: y})
		}
	}

	// Create scatter plot for reactions with vibrant, filled color
	if len(reactionPoints) > 0 {
		reactionScatter, err := plotter.NewScatter(reactionPoints)
		if err != nil {
			log.Printf("Error creating reaction scatter: %v", err)
		} else {
			// Use vibrant blue color for reactions
			reactionScatter.GlyphStyle.Color = color.RGBA{R: 30, G: 144, B: 255, A: 255} // Dodger Blue
			reactionScatter.GlyphStyle.Radius = vg.Points(6)                             // Larger radius for better visibility
			p.Add(reactionScatter)
			p.Legend.Add("Reaction Send Duration", reactionScatter)
		}
	}

	// Save the plot to a PNG file
	if err := p.Save(12*vg.Inch, 6*vg.Inch, "send-duration-graph.png"); err != nil {
		log.Printf("Error saving plot: %v", err)
	} else {
		absPath, _ := filepath.Abs("send-duration-graph.png")
		fmt.Printf("Graph saved to: %s\n", absPath)
	}
}

// analyzeDeliveryTime analyzes the delivery time to infer device state
func analyzeDeliveryTime(deliveryTime time.Duration) DeviceState {
	// These thresholds are estimates and may need adjustment based on testing
	const (
		fastThreshold   = 2 * time.Second  // Very fast - likely unlocked with WhatsApp open
		mediumThreshold = 10 * time.Second // Medium - likely unlocked but WhatsApp in background
		slowThreshold   = 30 * time.Second // Slow - likely locked or WhatsApp closed
	)

	if deliveryTime <= fastThreshold {
		return StateUnlockedWhatsAppOpen
	} else if deliveryTime <= mediumThreshold {
		return StateUnlockedWhatsAppClosed
	} else if deliveryTime <= slowThreshold {
		return StateLocked
	} else {
		// Very slow or no delivery - could be locked, WhatsApp closed, or network issues
		return StateLocked
	}
}
