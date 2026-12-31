package repositories

import (
	"github.com/x-factor-machine/quicktask/internal/models"
)

type UserRepository interface {
	Save(user models.User) error
	FindByEmail(email string) (*models.User, error)
}
