use serde::{Deserialize, Serialize};
use std::fs;
use std::path::Path;

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct AppSecrets {
    pub jwt_secret: String,
    pub jwt_refresh_secret: String,
    pub encryption_key: String,
}

fn random_hex_32() -> Result<String, String> {
    let mut buf = [0u8; 32];
    getrandom::getrandom(&mut buf).map_err(|e| format!("failed to generate random bytes: {e}"))?;
    let mut hex = String::with_capacity(64);
    for byte in buf {
        use std::fmt::Write;
        let _ = write!(&mut hex, "{byte:02x}");
    }
    Ok(hex)
}

/// Loads persisted machine-local secrets from `<data_dir>/secrets.json`, or
/// generates and saves fresh cryptographically random 256-bit secrets on
/// first launch so standalone users never have to manage `.env` keys.
pub fn load_or_create(data_dir: &Path) -> Result<AppSecrets, String> {
    fs::create_dir_all(data_dir)
        .map_err(|e| format!("create app data dir {}: {e}", data_dir.display()))?;

    let path = data_dir.join("secrets.json");
    if path.exists() {
        let raw = fs::read_to_string(&path)
            .map_err(|e| format!("read {}: {e}", path.display()))?;
        if let Ok(parsed) = serde_json::from_str::<AppSecrets>(&raw) {
            if parsed.jwt_secret.len() >= 32
                && parsed.jwt_refresh_secret.len() >= 32
                && parsed.encryption_key.len() == 64
            {
                return Ok(parsed);
            }
        }
    }

    let secrets = AppSecrets {
        jwt_secret: random_hex_32()?,
        jwt_refresh_secret: random_hex_32()?,
        encryption_key: random_hex_32()?,
    };

    let json = serde_json::to_string_pretty(&secrets)
        .map_err(|e| format!("serialize secrets: {e}"))?;
    fs::write(&path, json).map_err(|e| format!("write {}: {e}", path.display()))?;

    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let _ = fs::set_permissions(&path, fs::Permissions::from_mode(0o600));
    }

    Ok(secrets)
}
