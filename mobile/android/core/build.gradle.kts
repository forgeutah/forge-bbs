// The Rust core as Kotlin wants it.
//
// Two folders here are build output, written by ../../scripts/build-android.sh
// and not checked in:
//
//   src/main/jniLibs/            the compiled core, one folder per ABI
//   src/main/kotlin-generated/   the Kotlin that UniFFI generates over it
//
// What is written by hand is in src/main/kotlin: the calls as suspend
// functions, the events as a Flow, the session in the keystore.
plugins {
    alias(libs.plugins.android.library)
}

android {
    namespace = "dev.forgeut.bbs.kit"
    compileSdk = libs.versions.compile.sdk.get().toInt()

    defaultConfig {
        minSdk = libs.versions.min.sdk.get().toInt()
        consumerProguardFiles("consumer-rules.pro")
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    sourceSets.named("main") {
        kotlin.directories.add("src/main/kotlin-generated")
    }
}

dependencies {
    // The @aar is what brings JNA's own native library for each ABI.
    api("net.java.dev.jna:jna:${libs.versions.jna.get()}@aar")
    api(libs.coroutines.android)
}
