package application

import (
	"fmt"
	"net/http"
	"slices"

	"github.com/dujiao-next/internal/crypto"
	supplycontract "github.com/dujiao-next/internal/modules/supply/contract"
	supplydomain "github.com/dujiao-next/internal/modules/supply/domain"
)

var proofContentTypes = []string{"image/jpeg", "image/png", "image/webp", "application/pdf"}

// ProofContent 是解密后的付款凭证。
type ProofContent struct {
	ContentType string
	Content     []byte
}

// UploadProof 加密保存一张付款凭证并返回 ID。文件类型以内容为准，不看扩展名。
func (s *Service) UploadProof(supplierID uint, content []byte) (uint, error) {
	if len(content) > supplydomain.MaxProofBytes {
		return 0, supplycontract.ErrProofTooLarge
	}
	contentType := http.DetectContentType(content)
	if !slices.Contains(proofContentTypes, contentType) {
		return 0, supplycontract.ErrProofType
	}
	sealed, err := crypto.EncryptBytes(s.vault.encryptionKey, content)
	if err != nil {
		return 0, fmt.Errorf("encrypt payment proof: %w", err)
	}
	now := s.now()
	proof := &supplydomain.PaymentProof{
		SupplierID: supplierID, ContentType: contentType, Size: len(content), ContentCipher: sealed, CreatedAt: now,
	}
	err = s.store.WithinTransaction(func(tx supplycontract.Store) error {
		active, err := tx.LockActiveSupplier(supplierID)
		if err != nil {
			return err
		}
		if !active {
			return supplycontract.ErrSupplierDisabled
		}
		if err := tx.DeleteUnusedProofs(supplierID, now.Add(-supplydomain.UnusedProofTTL)); err != nil {
			return err
		}
		unused, err := tx.CountUnusedProofs(supplierID)
		if err != nil {
			return err
		}
		if unused >= supplydomain.MaxUnusedProofs {
			return supplycontract.ErrProofQuota
		}
		return tx.CreateProof(proof)
	})
	if err != nil {
		return 0, err
	}
	return proof.ID, nil
}

// SupplierProof 只返回该供应商自己的付款凭证。
func (s *Service) SupplierProof(supplierID, id uint) (*ProofContent, error) {
	proof, err := s.store.ProofByID(id)
	if err != nil {
		return nil, err
	}
	if proof == nil || proof.SupplierID != supplierID {
		return nil, supplycontract.ErrProofNotFound
	}
	return s.openProof(*proof)
}

// AdminProof 供有权限的后台人员审核时查看任意供应商的付款凭证。
func (s *Service) AdminProof(id uint) (*ProofContent, error) {
	proof, err := s.store.ProofByID(id)
	if err != nil {
		return nil, err
	}
	if proof == nil {
		return nil, supplycontract.ErrProofNotFound
	}
	return s.openProof(*proof)
}

func (s *Service) openProof(proof supplydomain.PaymentProof) (*ProofContent, error) {
	content, err := crypto.DecryptBytes(s.vault.encryptionKey, proof.ContentCipher)
	if err != nil {
		return nil, fmt.Errorf("decrypt payment proof: %w", err)
	}
	return &ProofContent{ContentType: proof.ContentType, Content: content}, nil
}
