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
    // The kinds of phone the sync is built for (build-core.ps1): not 32-bit x86, which
    // libraries bring code for and where the app would not start.
    ndk { abiFilters += listOf("arm64-v8a", "armeabi-v7a", "x86_64") }
    // The copy downloaded from the website (FOLDERSYNC_CHANNEL=website) tells
    // of newer versions there; one from Google Play never does (Play updates it).
    buildConfigField("boolean", "WEBSITE_BUILD", (System.getenv("FOLDERSYNC_CHANNEL") == "website").toString())
  }
  buildFeatures {
    compose = true
    buildConfig = true
  }
  buildTypes {
    release {
      // Smaller download: unused code and resources left out (proguard-rules.pro keeps the sync's bindings).
      isMinifyEnabled = true
      isShrinkResources = true
      proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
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
    // The sync's native code compressed in the APK (unpacked when installed):
    // a third of the download.
    jniLibs { useLegacyPackaging = true }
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
  // Scanning a room's QR code: the camera, and an open-source decoder on the phone.
  implementation("androidx.camera:camera-camera2:1.5.1")
  implementation("androidx.camera:camera-lifecycle:1.5.1")
  implementation("androidx.camera:camera-view:1.5.1")
  implementation("com.google.zxing:core:3.5.3")
  constraints {
    // Brought in by another library as 1.1.0, which Google Play reports as outdated.
    implementation("androidx.fragment:fragment:1.8.9")
  }
  testImplementation("junit:junit:4.13.2")
}
