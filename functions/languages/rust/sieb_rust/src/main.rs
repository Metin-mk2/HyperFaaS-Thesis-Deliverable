use function_runtime_interface::{common, Function};
use serde::{Deserialize, Serialize};
use std::time::Instant;

#[derive(Deserialize)]
struct Input {
    number: usize,
}

#[derive(Serialize)]
struct Output {
    #[serde(rename = "IsPrime")]
    result: bool,
    #[serde(rename = "execution_time")]
    execution_time: f64,
}

fn sieve_handler(n: usize) -> bool {
    #[derive(Clone, Copy)]
    struct NumberState {
        is_prime: bool,
    }

    let mut sieve = vec![NumberState { is_prime: false }; n + 1];

    for i in 2..=n {
        sieve[i].is_prime = true;
    }

    for i in 2..=n {
        if sieve[i].is_prime {
            let mut j = i * 2;
            while j <= n {
                sieve[j].is_prime = false;
                j += i;
            }
        }
    }

    sieve[n].is_prime
}

fn handler(req: &common::CallRequest) -> Result<common::CallResponse, String> {

    let start = Instant::now();

    let input: Input = serde_json::from_slice(&req.data)
        .map_err(|e| format!("invalid input: {}", e))?;

    let erg = sieve_handler(input.number);

    let duration = start.elapsed();
    let execution_time = duration.as_secs_f64() * 1000.0;

    let res = Output {
        result: erg,
        execution_time,
    };

    let out = serde_json::to_vec(&res)
        .map_err(|e| format!("failed to serialize output: {}", e))?;

    Ok(common::CallResponse {
        data: out,
        error: None,
    })
}

fn main() {
    let f = Function::new(10);
    f.ready(handler);
}