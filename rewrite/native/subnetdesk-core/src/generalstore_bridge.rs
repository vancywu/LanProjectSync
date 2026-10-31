//! Narrow C ABI used by GeneralStore's Go/Wails host. The upstream Flutter UI
//! remains available, while this adapter gives GeneralStore its own lifecycle,
//! event queue, and frame-copy boundary.

use crate::{
    flutter,
    flutter_ffi::{self, EventToUI, SessionID},
    lan_server::LanServer,
};
use hbb_common::{config::{self, Config, LocalConfig}, lan::PROTOCOL_VERSION, log, tokio};
use serde::{Deserialize, Serialize};
use serde_json::json;
use std::{
    collections::{HashMap, VecDeque},
    ffi::{CStr, CString},
    os::raw::{c_char, c_int},
    str::FromStr,
    sync::{Mutex, Once, OnceLock},
    time::Duration,
};
use zeroize::Zeroize;

const APPROVAL_TIMEOUT: Duration = Duration::from_secs(60);
const MAX_PENDING_APPROVALS: usize = 16;

#[derive(Clone, Debug, Serialize)]
struct ControlApprovalRequest {
    id: String,
    peer_id: String,
    peer_name: String,
    address: String,
    expires_in_secs: u64,
}

#[derive(Default)]
struct ApprovalBroker {
    waiting: HashMap<String, tokio::sync::oneshot::Sender<bool>>,
    queue: VecDeque<ControlApprovalRequest>,
}

static APPROVAL_BROKER: OnceLock<Mutex<ApprovalBroker>> = OnceLock::new();

fn approval_broker() -> &'static Mutex<ApprovalBroker> {
    APPROVAL_BROKER.get_or_init(|| Mutex::new(ApprovalBroker::default()))
}

pub(crate) async fn request_control_approval(
    id: String,
    peer_id: String,
    peer_name: String,
    address: String,
) -> bool {
    let (sender, receiver) = tokio::sync::oneshot::channel();
    {
        let Ok(mut broker) = approval_broker().lock() else {
            return false;
        };
        if broker.waiting.len() >= MAX_PENDING_APPROVALS || broker.waiting.contains_key(&id) {
            return false;
        }
        broker.waiting.insert(id.clone(), sender);
        broker.queue.push_back(ControlApprovalRequest {
            id: id.clone(),
            peer_id,
            peer_name,
            address,
            expires_in_secs: APPROVAL_TIMEOUT.as_secs(),
        });
    }
    let approved = matches!(
        tokio::time::timeout(APPROVAL_TIMEOUT, receiver).await,
        Ok(Ok(true))
    );
    if let Ok(mut broker) = approval_broker().lock() {
        broker.waiting.remove(&id);
        broker.queue.retain(|request| request.id != id);
    }
    approved
}

fn take_control_approval() -> Option<ControlApprovalRequest> {
    let mut broker = approval_broker().lock().ok()?;
    while let Some(request) = broker.queue.pop_front() {
        if broker.waiting.contains_key(&request.id) {
            return Some(request);
        }
    }
    None
}

fn decide_control_approval(id: &str, approved: bool) -> bool {
    let Some(sender) = approval_broker().lock().ok().and_then(|mut broker| broker.waiting.remove(id)) else {
        return false;
    };
    sender.send(approved).is_ok()
}

fn deny_pending_control_approvals() {
    let senders = if let Ok(mut broker) = approval_broker().lock() {
        broker.queue.clear();
        broker.waiting.drain().map(|(_, sender)| sender).collect::<Vec<_>>()
    } else {
        Vec::new()
    };
    for sender in senders {
        let _ = sender.send(false);
    }
}

static INIT: Once = Once::new();
static SERVER: Once = Once::new();

#[derive(Default, Deserialize)]
#[serde(default)]
struct Request {
    action: String,
    data_dir: String,
    session_id: String,
    endpoint: String,
    username: String,
    password: String,
    approval_id: String,
    port: u16,
    enabled: bool,
    approved: bool,
    display: usize,
    name: String,
    down: bool,
    press: bool,
    alt: bool,
    ctrl: bool,
    shift: bool,
    command: bool,
    mouse: String,
}

fn read_request(input: *const c_char) -> Result<Request, String> {
    if input.is_null() {
        return Err("request is null".to_owned());
    }
    let raw = unsafe { CStr::from_ptr(input) }
        .to_str()
        .map_err(|_| "request is not UTF-8".to_owned())?;
    serde_json::from_str(raw).map_err(|err| format!("invalid request: {err}"))
}

fn into_c_string(value: String) -> *mut c_char {
    CString::new(value.replace('\0', "�"))
        .unwrap_or_default()
        .into_raw()
}

fn ok(value: serde_json::Value) -> String {
    value.to_string()
}

fn error(message: impl ToString) -> String {
    json!({ "error": message.to_string() }).to_string()
}

fn parse_session(value: &str) -> Result<SessionID, String> {
    SessionID::from_str(value).map_err(|_| "invalid session id".to_owned())
}

fn initialize(data_dir: &str) -> Result<(), String> {
    if data_dir.trim().is_empty() {
        return Err("data directory is required".to_owned());
    }
    std::fs::create_dir_all(data_dir).map_err(|err| err.to_string())?;
    INIT.call_once(|| {
        *config::APP_NAME.write().unwrap() = "GeneralStore-SubnetDesk".to_owned();
        flutter_ffi::main_init(data_dir.to_owned(), String::new());
        *config::APP_NAME.write().unwrap() = "GeneralStore-SubnetDesk".to_owned();
        let _ = crate::common::global_init();
        LocalConfig::set_option(
            base::config::keys::OPTION_TEXTURE_RENDER.to_owned(),
            "N".to_owned(),
        );
        Config::set_option("lan-discovery-enabled".to_owned(), "Y".to_owned());
        // A host listener is an explicit user action. Do not inherit an enabled
        // service flag from an older session when the embedded runtime loads.
        Config::set_option("stop-service".to_owned(), "Y".to_owned());
    });
    SERVER.call_once(|| {
        let _ = std::thread::Builder::new()
            .name("generalstore-subnetdesk-lan".to_owned())
            .spawn(|| {
                let runtime = match tokio::runtime::Builder::new_multi_thread()
                    .enable_all()
                    .build()
                {
                    Ok(runtime) => runtime,
                    Err(err) => {
                        log::error!("GeneralStore SubnetDesk runtime failed: {err}");
                        return;
                    }
                };
                runtime.block_on(LanServer::start());
            });
    });
    flutter_ffi::main_discover();
    Ok(())
}

fn call(request: &mut Request) -> String {
    match request.action.as_str() {
        "init" => match initialize(&request.data_dir) {
            Ok(()) => ok(json!({ "ready": true, "version": crate::VERSION })),
            Err(err) => error(err),
        },
        "peers" => {
            if let Err(err) = initialize(&request.data_dir) {
                if !request.data_dir.is_empty() {
                    return error(err);
                }
            }
            let peers = flutter_ffi::main_get_lan_peers();
            if peers.is_empty() { "[]".to_owned() } else { peers }
        }
        "host_status" => {
            let configured = Config::lan_credentials_configured();
            let paused = Config::get_option("stop-service") == "Y";
            ok(json!({
                "configured": configured,
                "enabled": configured && !paused,
                "username": "",
                "port": Config::get_option("lan-listen-port").parse::<u16>().unwrap_or(21118),
            }))
        }
        "configure_host" => {
            if request.password.is_empty() {
                return error("password is required");
            }
            let result = hbb_common::lan::validate_username(&request.username)
                .and_then(|username| {
                    hbb_common::lan::validate_password(request.password.as_bytes())?;
                    Config::set_lan_credentials(&username, request.password.as_bytes())?;
                    Ok(())
                });
            request.password.zeroize();
            if let Err(err) = result {
                return error(err);
            }
            let port = if (1..=65535).contains(&request.port) { request.port } else { 21118 };
            Config::set_option("lan-listen-port".to_owned(), port.to_string());
            Config::set_option("lan-listen-addresses".to_owned(), String::new());
            Config::set_option("lan-allowed-networks".to_owned(), String::new());
            Config::set_option("lan-discovery-enabled".to_owned(), "Y".to_owned());
            Config::set_option("web-access-enabled".to_owned(), "N".to_owned());
            Config::set_option("generalstore-remote-approval".to_owned(), "Y".to_owned());
            Config::set_option("stop-service".to_owned(), String::new());
            LanServer::restart();
            ok(json!({ "enabled": true, "port": port }))
        }
        "set_host_enabled" => {
            if request.enabled && !Config::lan_credentials_configured() {
                let username = "GeneralStore";
                let mut password = uuid::Uuid::new_v4().to_string().into_bytes();
                let result = Config::set_lan_credentials(username, &password);
                password.zeroize();
                if let Err(err) = result {
                    return error(err);
                }
            }
            Config::set_option("generalstore-remote-approval".to_owned(), "Y".to_owned());
            Config::set_option("lan-listen-addresses".to_owned(), String::new());
            Config::set_option("lan-allowed-networks".to_owned(), String::new());
            Config::set_option("lan-discovery-enabled".to_owned(), "Y".to_owned());
            Config::set_option("web-access-enabled".to_owned(), "N".to_owned());
            if request.enabled {
                Config::set_option("lan-listen-port".to_owned(), "21118".to_owned());
            }
            Config::set_option(
                "stop-service".to_owned(),
                if request.enabled { String::new() } else { "Y".to_owned() },
            );
            if !request.enabled {
                deny_pending_control_approvals();
            }
            LanServer::restart();
            ok(json!({ "enabled": request.enabled }))
        }
        "next_approval" => match take_control_approval() {
            Some(request) => ok(serde_json::to_value(request).unwrap_or_default()),
            None => "null".to_owned(),
        },
        "decide_approval" => {
            if request.approval_id.is_empty() || request.approval_id.len() > 64 {
                return error("invalid approval request");
            }
            if decide_control_approval(&request.approval_id, request.approved) {
                ok(json!({ "decided": true }))
            } else {
                error("approval request expired or is no longer pending")
            }
        }
        "connect" => {
            let session_id = match parse_session(&request.session_id) {
                Ok(id) => id,
                Err(err) => return error(err),
            };
            let mut credential = json!({
                "lan_version": PROTOCOL_VERSION,
                "username": request.username,
                "password": request.password,
                "remember": false,
            }).to_string();
            request.password.zeroize();
            let added = flutter::session_add(
                &session_id,
                &request.endpoint,
                false,
                false,
                false,
                false,
                false,
                credential.clone(),
            );
            credential.zeroize();
            if let Err(err) = added {
                return error(err);
            }
            if let Err(err) = flutter::session_start_generalstore(&session_id, &request.endpoint) {
                flutter_ffi::session_close(session_id);
                return error(err);
            }
            ok(json!({ "session_id": session_id.to_string(), "state": "connecting" }))
        }
        "close" => match parse_session(&request.session_id) {
            Ok(session_id) => {
                flutter_ffi::session_close(session_id);
                ok(json!({ "closed": true }))
            }
            Err(err) => error(err),
        },
        "event" => match parse_session(&request.session_id) {
            Ok(session_id) => match flutter::session_pop_generalstore_event(&session_id) {
                Some(EventToUI::Event(value)) => ok(json!({ "type": "event", "data": value })),
                Some(EventToUI::Rgba(display)) => ok(json!({ "type": "frame", "display": display })),
                Some(EventToUI::Texture(display, _)) => ok(json!({ "type": "texture", "display": display })),
                None => String::new(),
            },
            Err(err) => error(err),
        },
        "mouse" => match parse_session(&request.session_id) {
            Ok(session_id) => {
                flutter_ffi::session_send_mouse(session_id, request.mouse.clone());
                ok(json!({ "sent": true }))
            }
            Err(err) => error(err),
        },
        "key" => match parse_session(&request.session_id) {
            Ok(session_id) => {
                flutter_ffi::session_input_key(
                    session_id,
                    request.name.clone(),
                    request.down,
                    request.press,
                    request.alt,
                    request.ctrl,
                    request.shift,
                    request.command,
                );
                ok(json!({ "sent": true }))
            }
            Err(err) => error(err),
        },
        "text" => match parse_session(&request.session_id) {
            Ok(session_id) => {
                flutter_ffi::session_input_string(session_id, request.name.clone());
                ok(json!({ "sent": true }))
            }
            Err(err) => error(err),
        },
        "enter" => match parse_session(&request.session_id) {
            Ok(session_id) => {
                flutter_ffi::session_enter_or_leave(session_id, request.enabled);
                ok(json!({ "sent": true }))
            }
            Err(err) => error(err),
        },
        _ => error("unsupported action"),
    }
}

#[no_mangle]
pub unsafe extern "C" fn gs_call_json(request: *const c_char) -> *mut c_char {
    let result = match read_request(request) {
        Ok(mut request) => call(&mut request),
        Err(err) => error(err),
    };
    into_c_string(result)
}

#[no_mangle]
pub unsafe extern "C" fn gs_copy_frame(
    session: *const c_char,
    display: usize,
    target: *mut u8,
    capacity: usize,
    width: *mut usize,
    height: *mut usize,
    stride: *mut usize,
) -> isize {
    if session.is_null() || target.is_null() || width.is_null() || height.is_null() || stride.is_null() {
        return -1;
    }
    let parsed = match CStr::from_ptr(session).to_str().ok().and_then(|text| SessionID::from_str(text).ok()) {
        Some(id) => id,
        None => return -1,
    };
    let output = std::slice::from_raw_parts_mut(target, capacity);
    match flutter::session_copy_rgba(parsed, display, output) {
        Some((length, frame_width, frame_height, frame_stride)) => {
            *width = frame_width;
            *height = frame_height;
            *stride = frame_stride;
            length as isize
        }
        None => 0,
    }
}

#[no_mangle]
pub unsafe extern "C" fn gs_frame_size(session: *const c_char, display: usize) -> usize {
    if session.is_null() {
        return 0;
    }
    let parsed = match CStr::from_ptr(session)
        .to_str()
        .ok()
        .and_then(|text| SessionID::from_str(text).ok())
    {
        Some(id) => id,
        None => return 0,
    };
    flutter::session_get_rgba_size(parsed, display)
}

#[no_mangle]
pub unsafe extern "C" fn gs_free_string(value: *mut c_char) {
    if !value.is_null() {
        drop(CString::from_raw(value));
    }
}

#[no_mangle]
pub unsafe extern "C" fn gs_string_len(value: *const c_char) -> usize {
    if value.is_null() {
        return 0;
    }
    CStr::from_ptr(value).to_bytes().len()
}

#[no_mangle]
pub extern "C" fn gs_protocol_version() -> c_int {
    PROTOCOL_VERSION as c_int
}
