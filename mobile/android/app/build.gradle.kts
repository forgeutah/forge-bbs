// The Android app: the screens, in Compose. Everything about talking to the
// server is in :core.
plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.compose.compiler)
}

// The app's version is the repository's: scripts/version.sh, from the newest
// v* git tag. Nothing here needs editing for a release.
fun repoVersion(flag: String): String =
    providers.exec { commandLine("sh", rootDir.resolve("../../scripts/version.sh").path, flag) }
        .standardOutput.asText.get().trim()

android {
    namespace = "dev.forgeut.bbs.app"
    compileSdk = libs.versions.compile.sdk.get().toInt()

    defaultConfig {
        applicationId = "dev.forgeut.bbs"
        minSdk = libs.versions.min.sdk.get().toInt()
        targetSdk = libs.versions.compile.sdk.get().toInt()
        // Android wants a whole number of at least 1 that only goes up.
        versionCode = maxOf(1, repoVersion("--code").toInt())
        versionName = repoVersion("--base")
    }

    buildTypes {
        release {
            isMinifyEnabled = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"))
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    buildFeatures {
        compose = true
    }
}

dependencies {
    implementation(project(":core"))
    implementation(platform(libs.compose.bom))
    implementation(libs.activity.compose)
    implementation(libs.compose.material3)
    implementation(libs.compose.ui)
    implementation(libs.lifecycle.runtime.compose)
    implementation(libs.lifecycle.viewmodel.compose)
}
