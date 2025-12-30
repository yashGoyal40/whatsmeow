# WhatsApp Device State Analyzer

This project analyzes your phone's state (unlocked/locked, WhatsApp open/closed) by sending reactions to non-existent messages and measuring delivery times using the [whatsmeow](https://github.com/tulir/whatsmeow) library.

## How It Works

1. **Sends Reactions**: The program periodically sends reactions (👍) to non-existent messages on your WhatsApp number
2. **Tracks Delivery**: Monitors delivery receipts and measures the time between sending and receiving delivery confirmation
3. **Analyzes State**: Infers device state based on delivery time:
   - **Fast delivery (< 2s)**: Device is likely unlocked with WhatsApp open
   - **Medium delivery (2-10s)**: Device is likely unlocked but WhatsApp is in background
   - **Slow delivery (10-30s)**: Device is likely locked or WhatsApp is closed
   - **Very slow (> 30s)**: Device is likely locked or WhatsApp is not running

## Setup

1. **Clone the whatsmeow repository**:
   ```bash
   git clone https://github.com/tulir/whatsmeow.git whatsmeow-repo
   ```

2. **Install dependencies**:
   ```bash
   go mod tidy
   go mod download
   ```
   
   This will automatically install the QR code library (`github.com/skip2/go-qrcode`) needed for QR code image generation.

3. **Run the program**:
   ```bash
   go run main.go -phone=YOUR_PHONE_NUMBER
   ```

   Replace `YOUR_PHONE_NUMBER` with your WhatsApp number including country code (e.g., `918191824613` or `+918191824613` for Indian number, no dashes).

## Command Line Options

- `-phone`: Your WhatsApp phone number with country code (required)
- `-db`: Path to the database file (default: `whatsmeow.db`)
- `-interval`: Time interval between reaction sends (default: `30s`)

### Examples

```bash
# Send reactions every 30 seconds to phone number (Indian number example)
go run main.go -phone=918191824613
# or with + sign
go run main.go -phone=+918191824613

# Send reactions every 1 minute
go run main.go -phone=918191824613 -interval=1m

# Use custom database path
go run main.go -phone=918191824613 -db=mywhatsapp.db
```

## First Run

On the first run, the program will:
1. Generate a QR code in the terminal
2. Scan the QR code with your WhatsApp (Settings > Linked Devices > Link a Device)
3. Store the session in the database file
4. Start sending reactions and analyzing delivery times

## Output

The program will display:
- When reactions are sent
- Delivery receipts with delivery time and inferred device state
- Read receipts (if available)

Example output:
```
=== DELIVERY RECEIPT ===
Message ID: ABC123XYZ
Delivery Time: 1.5s
Inferred State: UNLOCKED_WHATSAPP_OPEN
Timestamp: 2025-01-01T12:00:00Z
========================
```

## Notes

- **Non-existent Messages**: WhatsApp may handle reactions to non-existent messages differently. The program uses random message IDs to attempt this.
- **Thresholds**: The delivery time thresholds are estimates and may need adjustment based on your network conditions and device behavior.
- **Privacy**: This tool analyzes your own device state. Use responsibly and in compliance with WhatsApp's terms of service.
- **Accuracy**: Delivery times can be influenced by network conditions, so the inferred state is an approximation.

## Dependencies

- [whatsmeow](https://github.com/tulir/whatsmeow) - Go library for WhatsApp Web API
- SQLite - For session storage

## License

This project is for educational purposes. Make sure to comply with WhatsApp's terms of service when using this tool.
