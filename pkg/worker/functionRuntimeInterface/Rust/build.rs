use std::env;
use std::path::PathBuf;

fn main() {
    let out_dir = PathBuf::from(env::var("OUT_DIR").unwrap());

    // If the given file changes, to rerun this build script.
    println!("cargo:rerun-if-changed=../../../../proto/common/common.proto");

    prost_build::Config::new()
        .out_dir(out_dir)
        .compile_protos(&["../../../../proto/common/common.proto"], &["../../../../proto/common/"])
        .unwrap();
}
