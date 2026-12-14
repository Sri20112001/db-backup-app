use crate::secrets::AppSecrets;
use std::net::TcpStream;
use std::path::Path;
use std::sync::Mutex;
use std::time::{Duration, Instant};
use tauri::AppHandle;
use tauri_plugin_shell::process::CommandChild;
use tauri_plugin_shell::ShellExt;

pub struct SidecarState {
    server: Mutex<Option<CommandChild>>,
    agent: Mutex<Option<CommandChild>>,
}

impl SidecarState {
    pub fn new() -> Self {
        Self {
            server: Mutex::new(None),
            agent: Mutex::new(None),
        }
    }

    pub fn stop_all(&self) {
        if let Ok(mut guard) = self.agent.lock() {
            if let Some(child) = guard.take() {
                let _ = child.kill();
            }
        }
        if let Ok(mut guard) = self.server.lock() {
            if let Some(child) = guard.take() {
                let _ = child.kill();
            }
        }
    }
}

fn wait_for_port(addr: &str, timeout: Duration) -> bool {
    let deadline = Instant::now() + timeout;
    while Instant::now() < deadline {
        if TcpStream::connect(addr).is_ok() {
            return true;
        }
        std::thread::sleep(Duration::from_millis(150));
    }
    false
}

/// Starts the bundled `vaultguard-server` (with embedded SQLite) and
/// `vaultguard-agent` sidecars, storing all state inside `data_dir`.
pub fn start_sidecars(
    app: &AppHandle,
    state: &SidecarState,
    data_dir: &Path,
    secrets: &AppSecrets,
) -> Result<(), String> {
    let db_path = data_dir.join("vaultguard.db");
    let db_dsn = format!("sqlite://{}", db_path.to_string_lossy());
    let agent_config = data_dir.join("agent-config.json");
    let agent_state = data_dir.join("agent-state.json");

    let server_cmd = app
        .shell()
        .sidecar("vaultguard-server")
        .map_err(|e| format!("locate vaultguard-server sidecar: {e}"))?
        .env("DATABASE_URL", db_dsn)
        .env("PORT", "7541")
        .env("GRPC_PORT", "9090")
        .env("JWT_SECRET", &secrets.jwt_secret)
        .env("JWT_REFRESH_SECRET", &secrets.jwt_refresh_secret)
        .env("ENCRYPTION_KEY", &secrets.encryption_key)
        .env(
            "CORS_ORIGIN",
            "http://localhost:7540,http://tauri.localhost,https://tauri.localhost,tauri://localhost",
        );

    let (_rx, server_child) = server_cmd
        .spawn()
        .map_err(|e| format!("spawn vaultguard-server: {e}"))?;

    if let Ok(mut guard) = state.server.lock() {
        *guard = Some(server_child);
    }

    // Wait briefly for the HTTP API to bind before starting the local agent.
    let _ = wait_for_port("127.0.0.1:7541", Duration::from_secs(10));

    let agent_cmd = app
        .shell()
        .sidecar("vaultguard-agent")
        .map_err(|e| format!("locate vaultguard-agent sidecar: {e}"))?
        .env("AGENT_SERVER", "http://127.0.0.1:7541/vaultguard/api")
        .env("AGENT_CONFIG_FILE", agent_config.to_string_lossy().as_ref())
        .env("AGENT_STATE_FILE", agent_state.to_string_lossy().as_ref())
        .env("AGENT_BROWSE_ADDR", "127.0.0.1:7546");

    let (_rx, agent_child) = agent_cmd
        .spawn()
        .map_err(|e| format!("spawn vaultguard-agent: {e}"))?;

    if let Ok(mut guard) = state.agent.lock() {
        *guard = Some(agent_child);
    }

    Ok(())
}
