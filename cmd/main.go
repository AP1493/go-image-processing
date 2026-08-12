package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/AP1493/go-image-processing/internal/gorm"
	"github.com/AP1493/go-image-processing/internal/handler"
	"github.com/AP1493/go-image-processing/internal/models"
	"github.com/AP1493/go-image-processing/internal/routes"
	"github.com/AP1493/go-image-processing/internal/server"
	"github.com/AP1493/go-image-processing/internal/storage"
	"github.com/joho/godotenv"
)

func main() {
	if err := godotenv.Load("../.env"); err != nil {
		panic("Error loading .env file")
	}

	startupCtx, cancelStartup := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelStartup()

	p, err := gorm.NewPostgresConnection()
	if err != nil {
		panic("Error connecting to database")
	}
	if err := p.Migrate(&models.User{}, &models.Image{}); err != nil {
		panic(fmt.Sprintf("Error running migrations: %v", err))
	}

	s3Storage, err := storage.NewS3Storage(startupCtx)
	if err != nil {
		panic(fmt.Sprintf("Error creating S3 storage: %v", err))
	}

	app := server.NewFiberApp()
	handlerService := handler.NewHandlerService(p.Db, s3Storage)
	routes.NewRouteSetup(app, handlerService)

	go func() {
		if err := app.Listen(":3010"); err != nil {
			fmt.Println("Error starting server:", err)
			os.Exit(1)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	<-quit

	fmt.Println("Shutting down server ...")
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 1*time.Minute)
	defer cancelShutdown()
	if err := app.ShutdownWithContext(shutdownCtx); err != nil {
		fmt.Println("Error in shutdowning the app:", err)
	}
}
