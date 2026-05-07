# Supalite

**Supalite** is a lightweight, open-source administrative dashboard for SQLite databases, inspired by the Supabase experience. It provides a powerful yet simple interface to manage your data, schema, and API endpoints without the overhead of complex infrastructure.

![Supalite Dashboard](screenshots/dashboard.png)

## 🚀 Features

- **📊 Table Editor**: A clean, spreadsheet-like interface to view, insert, update, and delete records.
- **🏗️ Schema Blueprint**: Design your database visually. Create tables, define columns, and manage **Foreign Key** relationships with an intuitive "Blueprint" UI.
- **⚡ Auto-generated REST API**: Instantly get a fully-functional REST API (CRUD) for every table in your SQLite database.
- **🔍 SQL Editor**: Run raw SQL queries with syntax highlighting and instant results.
- **🛰️ Realtime Monitoring**: Listen to database changes over WebSockets.
- **📦 Zero Config**: Just point it to an `.db` file and you're ready to go.
- **🐳 Docker Ready**: Deploy anywhere in seconds using Docker Compose.

## 🛠️ Tech Stack

- **Backend**: Go (Golang) with Chi router.
- **Frontend**: Svelte with Vite for a blazing fast UI.
- **Database**: SQLite (The world's most deployed database).

## 🚦 Getting Started

### Using Docker (Recommended)

1. Clone the repository:
   ```bash
   git clone https://github.com/yourusername/supalite.git
   cd supalite
   ```
2. Start the services:
   ```bash
   docker compose up --build
   ```
3. Access the dashboard at **[http://localhost:3000](http://localhost:3000)**.

### Local Development

#### Prerequisites
- Go 1.22+
- Node.js 20+

#### Steps
1. **Frontend**:
   ```bash
   cd ui
   npm install
   npm run dev
   ```
   *Note: The frontend is configured to run with `--host`, allowing access from any device on your local network (e.g., `http://192.168.1.x:5173`).*

2. **Backend**:
   In a new terminal:
   ```bash
   DB_PATH=./my_database.db PORT=3000 go run ./cmd/supalite/main.go
   ```

3. Open the **Local UI** at `http://localhost:5173` or the **Network UI** shown in your terminal.

## 📱 Mobile Access

Supalite is fully responsive and mobile-ready. Since the development server and Docker containers bind to `0.0.0.0`, you can access your dashboard from your smartphone or tablet by visiting your computer's local IP address on the specified port.

Supalite generates a PostgREST-style API for your tables.

### Endpoints
- `GET /api/rest/v1/{table}` - Read records
- `POST /api/rest/v1/{table}` - Insert records
- `PATCH /api/rest/v1/{table}` - Update records (supports filters)
- `DELETE /api/rest/v1/{table}` - Delete records (supports filters)

### Filtering Examples
- **Equality**: `?id=eq.1`
- **Like**: `?name=like.*john*`
- **In**: `?status=in.active,pending`
- **Ordering**: `?order=created_at.desc`
- **Pagination**: `?limit=10&offset=20`

## 🤝 Contributing

Contributions are welcome! Feel free to open issues or submit pull requests to help improve Supalite.

## 📄 License

This project is licensed under the MIT License - see the [LICENSE](LICENSE) file for details.
