use prost::Message;
use std::sync::OnceLock;

pub mod common {
    include!(concat!(env!("OUT_DIR"), "/common.rs"));
}

type HandlerFn = Box<dyn Fn(&common::CallRequest) -> Result<common::CallResponse, String> + Send + Sync>;
static GLOBAL_HANDLER: OnceLock<HandlerFn> = OnceLock::new();

pub struct Function {
    pub timeout_seconds: u32,
}

impl Function {
    pub fn new(timeout: u32) -> Self {
        Function { timeout_seconds: timeout }
    }

    pub fn ready<F>(&self, handler: F)
    where
        F: Fn(&common::CallRequest) -> Result<common::CallResponse, String> + Send + Sync + 'static,
    {
        GLOBAL_HANDLER.set(Box::new(handler)).map_err(|_| "Handler already set").unwrap();
    }
}
//Inspired by: https://radu-matei.com/pdf/practical-guide-to-wasm-memory.pdf
#[no_mangle]
pub extern "C" fn allocate(size: u32) -> u32 {
    let mut buf: Vec<u8> = Vec::with_capacity(size as usize);
    let ptr = buf.as_mut_ptr();
    std::mem::forget(buf);
    ptr as usize as u32
}

#[no_mangle]
pub extern "C" fn deallocate(ptr: u32, size: u32) {
    unsafe {
        let _ = Vec::from_raw_parts(ptr as *mut u8, 0, size as usize);
    }
}

#[no_mangle]
pub extern "C" fn process(ptr: u32, size: u32) -> u64 {

    // 4. read byte array from WASM linear memory
    let req_bytes = unsafe { std::slice::from_raw_parts(ptr as *const u8, size as usize) };

    // Unmarshal data into the corresponding Protocol Buffers structure
    let req = match common::CallRequest::decode(req_bytes) {
        Ok(r) => r,
        Err(e) => return return_error(&e.to_string()),
    };

    let handler = match GLOBAL_HANDLER.get() {
        Some(h) => h,
        None => return return_error("Handler not set"),
    };

	// Execute handler
    let resp = match handler(&req) {
        Ok(r) => r,
        Err(e) => common::CallResponse {
            data: vec![],
            error: Some(common::Error { message: e }),
        },
    };

    let mut resp_bytes = Vec::new();
    if let Err(e) = resp.encode(&mut resp_bytes) {
        return return_error(&e.to_string());
    }

	// 5. allocates a second memory block to hold the
	//resulting response data and return pointer to it
    let resp_len = resp_bytes.len() as u32;
    let resp_ptr = allocate(resp_len);
    
    unsafe {
        std::ptr::copy_nonoverlapping(resp_bytes.as_ptr(), resp_ptr as *mut u8, resp_len as usize);
    }

    ((resp_ptr as u64) << 32) | (resp_len as u64)
}

fn return_error(msg: &str) -> u64 {
    let resp = common::CallResponse {
        data: vec![],
        error: Some(common::Error { message: msg.to_string() }),
    };
    let mut resp_bytes = Vec::new();
    let _ = resp.encode(&mut resp_bytes);
    let resp_len = resp_bytes.len() as u32;
    let resp_ptr = allocate(resp_len);
    unsafe {
        std::ptr::copy_nonoverlapping(resp_bytes.as_ptr(), resp_ptr as *mut u8, resp_len as usize);
    }
    ((resp_ptr as u64) << 32) | (resp_len as u64)
}
