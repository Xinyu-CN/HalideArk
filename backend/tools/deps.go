package tools

import (
	_ "github.com/aws/aws-sdk-go-v2/aws"
	_ "github.com/aws/aws-sdk-go-v2/config"
	_ "github.com/aws/aws-sdk-go-v2/credentials"
	_ "github.com/aws/aws-sdk-go-v2/service/s3"
	_ "github.com/go-chi/chi/v5"
	_ "github.com/go-chi/cors"
	_ "github.com/golang-jwt/jwt/v5"
	_ "github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/klauspost/reedsolomon"
	_ "github.com/rwcarlsen/goexif/exif"
	_ "github.com/zeebo/blake3"
	_ "golang.org/x/crypto/bcrypt"
	_ "golang.org/x/image/draw"
	_ "golang.org/x/image/font"
	_ "golang.org/x/image/webp"
)
