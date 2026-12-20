//! Generates the Swift and Kotlin bindings from the built library.
//! scripts/bindings.sh runs it; nothing ships with it.

fn main() {
    uniffi::uniffi_bindgen_main()
}
