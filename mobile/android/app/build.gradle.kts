// FolderSync for Android: the sync is the Go code of the computers' app
// (../../ package foldersync), bound with gomobile into libs/foldersync.aar
// (scripts/build.ps1 or build.sh in ..). The version is the computers' (VERSION).
plugins {
  id("com.android.application")
  id("org.jetbrains.kotlin.plugin.compose")
}

val appVersion = rootProject.file("../../VERSION").readText().trim()
val (major, minor, patch) = appVersion.split(".").map { it.toInt() }

android {
  namespace = "app.foldersync"
  compileSdk {
    version = release(37) { minorApiLevel = 2 }
  }
  defaultConfig {
    applicationId = "app.foldersync"
    minSdk = 29
    targetSdk = 36
    versionName = appVersion
    versionCode = major * 10000 + minor * 100 + patch
  }
  buildFeatures {
    compose = true
    buildConfig = true
  }
  buildTypes {
    release {
      isMinifyEnabled = false
      // Signed with the release key when one is given (FOLDERSYNC_KEYSTORE and the passwords).
      System.getenv("FOLDERSYNC_KEYSTORE")?.let { store ->
        signingConfig = signingConfigs.create("release") {
          storeFile = file(store)
          storePassword = System.getenv("FOLDERSYNC_KEYSTORE_PASSWORD")
          keyAlias = System.getenv("FOLDERSYNC_KEY_ALIAS") ?: "foldersync"
          keyPassword = System.getenv("FOLDERSYNC_KEY_PASSWORD") ?: System.getenv("FOLDERSYNC_KEYSTORE_PASSWORD")
        }
      }
    }
  }
  compileOptions {
    sourceCompatibility = JavaVersion.VERSION_17
    targetCompatibility = JavaVersion.VERSION_17
  }
  packaging {
    jniLibs { useLegacyPackaging = false }
  }
}

dependencies {
  implementation(files("libs/foldersync.aar"))
  implementation(platform("androidx.compose:compose-bom:2026.12.00"))
  implementation("androidx.compose.material3:material3")
  implementation("androidx.compose.ui:ui")
  implementation("androidx.activity:activity-compose:1.13.0")
  implementation("androidx.core:core-ktx:1.19.1")
  implementation("androidx.work:work-runtime-ktx:2.12.0")
  implementation("androidx.lifecycle:lifecycle-runtime-compose:2.11.1")
}
