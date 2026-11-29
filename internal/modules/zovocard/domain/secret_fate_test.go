package domain

import (
	"testing"
	"time"

	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
)

func TestImportedCDKReleased(t *testing.T) {
	deletedAt := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	orderID := uint(9)
	secret := func(status string, deleted *time.Time, order *uint) *cardsecretdomain.Secret {
		return &cardsecretdomain.Secret{Status: status, DeletedAt: deleted, OrderID: order}
	}
	tests := []struct {
		name     string
		linkedID uint
		secret   *cardsecretdomain.Secret
		want     bool
	}{
		{"deleted and never sold", 7, secret(cardsecretdomain.StatusAvailable, &deletedAt, nil), true},
		{"unlinked legacy record", 0, secret(cardsecretdomain.StatusAvailable, &deletedAt, nil), false},
		{"secret row missing", 7, nil, false},
		{"live available", 7, secret(cardsecretdomain.StatusAvailable, nil, nil), false},
		{"live reserved", 7, secret(cardsecretdomain.StatusReserved, nil, &orderID), false},
		{"live used", 7, secret(cardsecretdomain.StatusUsed, nil, &orderID), false},
		{"deleted reserved", 7, secret(cardsecretdomain.StatusReserved, &deletedAt, &orderID), false},
		{"deleted used", 7, secret(cardsecretdomain.StatusUsed, &deletedAt, &orderID), false},
		{"deleted available but tied to an order", 7, secret(cardsecretdomain.StatusAvailable, &deletedAt, &orderID), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := (ImportedCDK{CardSecretID: tt.linkedID}).Released(tt.secret); got != tt.want {
				t.Fatalf("Released = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSoldUnredeemed(t *testing.T) {
	deletedAt := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		secret *cardsecretdomain.Secret
		want   bool
	}{
		{"live reserved", &cardsecretdomain.Secret{Status: cardsecretdomain.StatusReserved}, true},
		{"live used", &cardsecretdomain.Secret{Status: cardsecretdomain.StatusUsed}, true},
		{"deleted reserved", &cardsecretdomain.Secret{Status: cardsecretdomain.StatusReserved, DeletedAt: &deletedAt}, true},
		{"deleted used", &cardsecretdomain.Secret{Status: cardsecretdomain.StatusUsed, DeletedAt: &deletedAt}, true},
		{"live available", &cardsecretdomain.Secret{Status: cardsecretdomain.StatusAvailable}, false},
		{"deleted available", &cardsecretdomain.Secret{Status: cardsecretdomain.StatusAvailable, DeletedAt: &deletedAt}, false},
		{"secret row missing", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SoldUnredeemed(tt.secret); got != tt.want {
				t.Fatalf("SoldUnredeemed = %v, want %v", got, tt.want)
			}
		})
	}
}
