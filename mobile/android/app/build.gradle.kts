plugins {
    id("com.android.application") version "8.10.1"
    id("org.jetbrains.kotlin.android") version "2.1.20"
    id("com.google.gms.google-services") version "4.4.2" apply false
}

if (file("google-services.json").exists()) apply(plugin = "com.google.gms.google-services")

val environment = providers.gradleProperty("dayguildEnvironment").orElse("production").get()
val domain = when (environment) {
    "production" -> "dayguild.com"
    "staging" -> "dev.teraniq.com"
    else -> error("dayguildEnvironment must be production or staging")
}

android {
    buildFeatures { buildConfig = true }
    namespace = "com.teraniq.dayguild"
    compileSdk = 36
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
    defaultConfig {
        applicationId = "com.teraniq.dayguild" + if (environment == "staging") ".staging" else ""
        manifestPlaceholders["appHost"] = "app.$domain"
        manifestPlaceholders["appLabel"] = if (environment == "staging") "Dayguild Staging" else "Dayguild"
        buildConfigField("String", "DOMAIN", "\"$domain\"")
        minSdk = 28
        targetSdk = 36
        versionCode = 1
        versionName = "1.0"
    }
}

kotlin {
    compilerOptions {
        jvmTarget.set(org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17)
    }
}

dependencies {
    implementation("androidx.webkit:webkit:1.14.0")
    implementation("androidx.credentials:credentials:1.5.0")
    implementation("androidx.credentials:credentials-play-services-auth:1.5.0")
    implementation("com.google.firebase:firebase-messaging:24.1.2")
}
